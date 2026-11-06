package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/bot"
	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/handler"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/notify"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/telegram"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

// minPollInterval protects IPMA from a typo like POLL_INTERVAL=5s. IPMA
// updates warnings a few times a day; polling faster gains nothing.
const minPollInterval = time.Minute

// minForecastInterval keeps forecast sweeps (~300 requests each) rare.
// IPMA updates its forecasts a few times a day.
const minForecastInterval = time.Hour

func main() {
	addr := envOrDefault("LISTEN_ADDR", ":8888")
	interval := pollInterval()
	publicURL := strings.TrimRight(os.Getenv("PUBLIC_URL"), "/")

	mock := os.Getenv("IPMA_MOCK") == "true"
	baseURL := envOrDefault("IPMA_BASE_URL", "https://api.ipma.pt")
	var client ipma.Client
	if mock {
		path := envOrDefault("IPMA_MOCK_FILE", "testdata/mock.json")
		log.Printf("running in mock mode — reading warnings from %s, no real API calls", path)
		client = ipma.MockClient{Path: path, Base: time.Now()}
	} else {
		log.Printf("using IPMA API at %s", baseURL)
		client = ipma.New(baseURL)
	}
	alerts := newAlertsPoller(mock, baseURL)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poller := warnings.NewPoller(client, interval)
	// Typed nil pointers must not leak into interfaces: nil means "off".
	var alertSource handler.WarningsSource
	var botAlerts bot.AlertSnapshots
	if alerts != nil {
		alertSource, botAlerts = alerts, alerts
	}
	var workers sync.WaitGroup
	var botName atomic.Value // string; empty until the bot has connected
	botName.Store("")

	// Subscriptions are optional: without a token the site works on its own.
	if token := os.Getenv("TELEGRAM_BOT_TOKEN"); token != "" {
		dbPath := envOrDefault("DB_PATH", "alertas.db")
		st, err := store.Open(dbPath)
		if err != nil {
			log.Fatalf("open database: %v", err)
		}
		defer st.Close()
		if n, err := st.CountChats(ctx); err == nil {
			log.Printf("subscriptions enabled (database %s, %d chats)", dbPath, n)
		}

		tg := telegram.New(token, os.Getenv("TELEGRAM_API_URL"))
		notifier := notify.New(st, tg, publicURL)
		// Runs on the poller's goroutine after each successful poll, so
		// notifications never overlap and the poller can't outrun them.
		poller.OnUpdate(func(s warnings.Snapshot) {
			if err := notifier.Process(ctx, s); err != nil && ctx.Err() == nil {
				log.Printf("notify: %v", err)
			}
		})
		if alerts != nil {
			alerts.OnUpdate(func(s forecast.Snapshot) {
				if err := notifier.ProcessAlerts(ctx, s); err != nil && ctx.Err() == nil {
					log.Printf("notify extra alerts: %v", err)
				}
			})
		}

		b := bot.New(tg, st, poller, botAlerts, publicURL)
		workers.Add(2)
		go func() {
			defer workers.Done()
			b.Run(ctx)
		}()
		go func() {
			defer workers.Done()
			connectBot(ctx, tg, &botName)
		}()
	} else {
		log.Println("TELEGRAM_BOT_TOKEN not set: Telegram subscriptions are disabled")
	}

	workers.Add(1)
	go func() {
		defer workers.Done()
		poller.Run(ctx)
	}()
	if alerts != nil {
		workers.Add(1)
		go func() {
			defer workers.Done()
			alerts.Run(ctx)
		}()
	}

	srv := &http.Server{
		Addr: addr,
		Handler: handler.NewMux(poller, handler.Config{
			TelegramBot: func() string { return botName.Load().(string) },
			Alerts:      alertSource,
		}),
		// ReadTimeout stops slow-loris attacks; requests are header-only GETs.
		ReadTimeout: 5 * time.Second,
		// Handlers only copy in-memory data, so 10s is generous.
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		log.Printf("listening on %s (polling IPMA every %s)", addr, interval)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	// Let the poller, notifier and bot finish before the database closes.
	workers.Wait()
}

// connectBot looks up the bot's username (for the website's subscribe link)
// and publishes its command menu, retrying until Telegram answers.
func connectBot(ctx context.Context, tg *telegram.Client, name *atomic.Value) {
	for delay := 5 * time.Second; ; delay = min(delay*2, 5*time.Minute) {
		me, err := tg.GetMe(ctx)
		if err == nil {
			name.Store(me.Username)
			log.Printf("connected to Telegram as @%s", me.Username)
			if err := tg.SetMyCommands(ctx, bot.Commands, bot.CommandOrder); err != nil {
				log.Printf("set bot commands: %v", err)
			}
			return
		}
		var apiErr *telegram.APIError
		if errors.As(err, &apiErr) && apiErr.Code == http.StatusUnauthorized {
			return // bot.Run logs the bad token
		}
		log.Printf("telegram getMe: %v (retrying in %s)", err, delay)
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// newAlertsPoller sets up the extra alerts (the site's own thresholds on
// IPMA's hourly forecast), or returns nil when FORECAST_INTERVAL=off.
func newAlertsPoller(mock bool, baseURL string) *forecast.Poller {
	s := envOrDefault("FORECAST_INTERVAL", "3h")
	if s == "off" || s == "0" {
		log.Println("FORECAST_INTERVAL=off: extra alerts are disabled")
		return nil
	}
	interval, err := time.ParseDuration(s)
	if err != nil {
		log.Fatalf("invalid FORECAST_INTERVAL %q: %v", s, err)
	}
	if interval < minForecastInterval {
		log.Printf("FORECAST_INTERVAL %s is below the %s minimum; using %s", interval, minForecastInterval, minForecastInterval)
		interval = minForecastInterval
	}

	rules := forecast.DefaultRules
	if path := os.Getenv("RULES_FILE"); path != "" {
		if rules, err = forecast.LoadRules(path); err != nil {
			log.Fatalf("%v", err)
		}
	}
	for _, r := range rules {
		log.Printf("extra alert rule %s: yellow %v, orange %v, red %v %s (below=%v)", r.Measure, r.Yellow, r.Orange, r.Red, r.Unit, r.Below)
	}

	if mock {
		path := envOrDefault("IPMA_MOCK_FORECAST_FILE", "testdata/forecast_aggregate.json")
		log.Printf("mock mode — forecasts from %s", path)
		return forecast.NewPoller(&forecast.MockClient{Path: path, Base: time.Now()}, rules, interval, 0)
	}
	log.Printf("extra alerts: fetching forecasts every %s", interval)
	return forecast.NewPoller(forecast.NewHTTPClient(baseURL), rules, interval, forecast.FetchGap)
}

func pollInterval() time.Duration {
	s := envOrDefault("POLL_INTERVAL", "5m")
	d, err := time.ParseDuration(s)
	if err != nil {
		log.Fatalf("invalid POLL_INTERVAL %q: %v", s, err)
	}
	if d < minPollInterval {
		log.Printf("POLL_INTERVAL %s is below the %s minimum; using %s", d, minPollInterval, minPollInterval)
		d = minPollInterval
	}
	return d
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
