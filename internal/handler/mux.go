package handler

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// WarningsSource is what the handlers need from the poller: the latest
// snapshot, already serialized.
type WarningsSource interface {
	SnapshotJSON() ([]byte, bool)
}

// Config is what the frontend needs to know about the server's setup.
type Config struct {
	// TelegramBot returns the bot's username, or "" when subscriptions are
	// off (no token) or the bot hasn't connected yet.
	TelegramBot func() string
	// Alerts serves the extra alerts (the site's own thresholds on IPMA's
	// forecast); nil when they're turned off, and /api/alerts is then 404.
	Alerts WarningsSource
}

// NewMux wires all routes and returns the root handler.
func NewMux(src WarningsSource, cfg Config) http.Handler {
	sub, _ := fs.Sub(webFS, "web")

	mux := http.NewServeMux()
	mux.Handle("GET /api/warnings", warningsHandler(src))
	mux.Handle("GET /api/alerts", alertsHandler(cfg.Alerts))
	mux.Handle("GET /api/areas", staticJSON(ipma.Areas))
	mux.Handle("GET /api/concelhos", staticJSON(ipma.Concelhos))
	mux.Handle("GET /api/config", configHandler(cfg))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("ok"))
	})
	mux.Handle("/", staticHandler(sub))
	return securityHeaders(mux)
}

// securityHeaders sets standard hardening headers on every response. Public
// TLS is terminated at the Cloudflare Tunnel edge, not in this binary, but
// Strict-Transport-Security still reaches the browser through the tunnel.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		h.Set("X-Frame-Options", "DENY")
		// img-src allows data: because Pico CSS renders its built-in icons
		// (accordion chevron, spinner, ...) as inline data: URI SVGs.
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'")
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		next.ServeHTTP(w, r)
	})
}

func warningsHandler(src WarningsSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, ok := src.SnapshotJSON()
		if !ok {
			// Only before the first successful poll (e.g. IPMA down at startup).
			w.Header().Set("Retry-After", "30")
			http.Error(w, "warnings not loaded yet", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, b, "public, max-age=60")
	}
}

func alertsHandler(src WarningsSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if src == nil {
			http.Error(w, "extra alerts are turned off", http.StatusNotFound)
			return
		}
		b, ok := src.SnapshotJSON()
		if !ok {
			// Until the first forecast sweep finishes (a few minutes).
			w.Header().Set("Retry-After", "60")
			http.Error(w, "alerts not computed yet", http.StatusServiceUnavailable)
			return
		}
		// Recomputed every few hours; 5 minutes keeps refreshes cheap.
		writeJSON(w, b, "public, max-age=300")
	}
}

func configHandler(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bot := ""
		if cfg.TelegramBot != nil {
			bot = cfg.TelegramBot()
		}
		b, _ := json.Marshal(map[string]string{"telegramBot": bot})
		writeJSON(w, b, "no-cache")
	}
}

// staticJSON serializes v once at startup and serves it with a long cache.
func staticJSON(v any) http.HandlerFunc {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // static data: a failure here is a programming error
	}
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, data, "public, max-age=86400")
	}
}

func staticHandler(fsys fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Assets are referenced with ?v= cache-busters, so they can be
		// immutable. index.html itself must revalidate, or a new release's
		// ?v= bumps would never reach returning visitors.
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, b []byte, cacheControl string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Write(b)
}
