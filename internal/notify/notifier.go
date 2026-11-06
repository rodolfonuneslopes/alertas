package notify

import (
	"context"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/telegram"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

// Sender is the part of the Telegram client the notifier needs.
type Sender interface {
	SendMessage(ctx context.Context, chatID int64, html string, markup *telegram.InlineKeyboardMarkup) error
}

// sendGap paces messages to ~25/s, under Telegram's ~30/s bot limit.
const sendGap = 40 * time.Millisecond

const maxAttempts = 3

// Notifier turns each new snapshot into notifications.
type Notifier struct {
	store     *store.Store
	sender    Sender
	publicURL string
	gap       time.Duration
	sleep     func(context.Context, time.Duration) error

	// sending makes the warnings and extra-alert pipelines (separate
	// goroutines) take turns, so together they stay under Telegram's rate.
	sending sync.Mutex
}

// New returns a Notifier. publicURL (may be empty) is linked from messages.
func New(st *store.Store, sender Sender, publicURL string) *Notifier {
	return &Notifier{store: st, sender: sender, publicURL: publicURL, gap: sendGap, sleep: sleepCtx}
}

// Process notifies subscribers about warnings in snap that are new or more
// severe than before, then records snap as seen.
//
// The state is saved only after sending, so a crash mid-way re-sends rather
// than loses notifications (at-least-once). The first run is no different:
// on a brand-new database every current warning is "new", but there are no
// subscribers yet, so nothing is sent.
func (n *Notifier) Process(ctx context.Context, snap warnings.Snapshot) error {
	prev, err := n.store.WarningState(ctx)
	if err != nil {
		return err
	}

	events := warnings.Diff(prev, snap.Warnings)
	if len(events) > 0 {
		subs, err := n.store.AllSubscriptions(ctx)
		if err != nil {
			return err
		}
		byChat := Match(events, subs)
		if len(byChat) > 0 {
			log.Printf("notify: %d new/escalated warnings, %d chats to notify", len(events), len(byChat))
			msgs := make(map[int64][]string, len(byChat))
			for chat, ms := range byChat {
				msgs[chat] = Render(NotificationHeader(len(ms)), ms, n.publicURL)
			}
			if err := n.sendAll(ctx, msgs); err != nil {
				return err // context cancelled: leave state unsaved so it's retried
			}
		}
	}
	return n.store.SaveWarningState(ctx, snap.Warnings, snap.FetchedAt)
}

// ProcessAlerts does for extra alerts what Process does for warnings:
// notify opted-in chats about alerts that are new or more severe, then
// record them. The first sweep after a deploy finds only alerts already in
// the state, so it doesn't repeat anything.
func (n *Notifier) ProcessAlerts(ctx context.Context, snap forecast.Snapshot) error {
	prev, err := n.store.AlertState(ctx)
	if err != nil {
		return err
	}
	events := forecast.Diff(prev, snap.Alerts)
	if len(events) > 0 {
		subs, err := n.store.ExtraSubscriptions(ctx)
		if err != nil {
			return err
		}
		byChat := MatchAlerts(events, subs)
		if len(byChat) > 0 {
			log.Printf("notify: %d new/escalated extra alerts, %d chats to notify", len(events), len(byChat))
			msgs := make(map[int64][]string, len(byChat))
			for chat, evs := range byChat {
				msgs[chat] = RenderAlerts(extraTitle(len(evs)), evs, snap.Rules, n.publicURL)
			}
			if err := n.sendAll(ctx, msgs); err != nil {
				return err
			}
		}
	}
	return n.store.SaveAlertState(ctx, snap.Alerts, snap.FetchedAt)
}

func extraTitle(n int) string {
	if n == 1 {
		return "Alerta extra"
	}
	return fmt.Sprintf("%d alertas extra", n)
}

// sendAll sends each chat its messages, in chat order.
func (n *Notifier) sendAll(ctx context.Context, byChat map[int64][]string) error {
	n.sending.Lock()
	defer n.sending.Unlock()
	chats := make([]int64, 0, len(byChat))
	for id := range byChat {
		chats = append(chats, id)
	}
	slices.Sort(chats) // deterministic order, for logs and tests

	sent, failed := 0, 0
	for _, chatID := range chats {
		for _, msg := range byChat[chatID] {
			err := n.send(ctx, chatID, msg)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if telegram.IsBlocked(err) {
				log.Printf("notify: chat %d blocked the bot or is gone; removing it", chatID)
				if _, err := n.store.DeleteChat(ctx, chatID); err != nil {
					log.Printf("notify: remove chat %d: %v", chatID, err)
				}
				break
			}
			if err != nil {
				log.Printf("notify: chat %d: giving up: %v", chatID, err)
				failed++
				continue
			}
			sent++
		}
	}
	log.Printf("notify: sent %d messages, %d failed", sent, failed)
	return nil
}

// send delivers one message, waiting out 429s and retrying transient
// failures a couple of times.
func (n *Notifier) send(ctx context.Context, chatID int64, msg string) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err = n.sleep(ctx, n.gap); err != nil {
			return err
		}
		err = n.sender.SendMessage(ctx, chatID, msg, nil)
		if err == nil || telegram.IsBlocked(err) {
			return err
		}
		wait, is429 := telegram.RetryAfter(err)
		if !is429 {
			wait = time.Duration(attempt) * 2 * time.Second
		}
		if attempt < maxAttempts {
			if err := n.sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	return err
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
