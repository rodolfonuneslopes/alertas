package notify

import (
	"context"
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
	SendMessage(ctx context.Context, chatID int64, html string, markup *telegram.InlineKeyboardMarkup) (int, error)
	EditMessageText(ctx context.Context, chatID int64, messageID int, html string, markup *telegram.InlineKeyboardMarkup) error
	DeleteMessage(ctx context.Context, chatID int64, messageID int) error
}

// deleteWindow is how old a message can be and still be deleted: Telegram
// allows 48 h; the margin covers clock skew and a slow pass. Older ones are
// edited down to a short "ended" note instead.
const deleteWindow = 47 * time.Hour

// sendGap paces messages to ~25/s, under Telegram's ~30/s bot limit.
const sendGap = 40 * time.Millisecond

const maxAttempts = 3

// Notifier turns each new snapshot into notifications.
type Notifier struct {
	store  *store.Store
	sender Sender
	gap    time.Duration
	sleep  func(context.Context, time.Duration) error
	now    func() time.Time // the clock messages are written against ("Hoje", "Em vigor")

	// sending makes the warnings and alerts pipelines (separate
	// goroutines) take turns, so together they stay under Telegram's rate.
	sending sync.Mutex
}

// New returns a Notifier.
func New(st *store.Store, sender Sender) *Notifier {
	return &Notifier{store: st, sender: sender, gap: sendGap, sleep: sleepCtx, now: time.Now}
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
			msgs := make(map[int64][]Message, len(byChat))
			for chat, ms := range byChat {
				msgs[chat] = Render(NotificationHeader(len(ms)), ms, n.now())
			}
			if err := n.sendAll(ctx, msgs); err != nil {
				return err // context cancelled: leave state unsaved so it's retried
			}
		}
	}
	if err := n.store.SaveWarningState(ctx, snap.Warnings, snap.FetchedAt); err != nil {
		return err
	}
	ends := make(map[string]time.Time, len(snap.Warnings))
	for _, w := range snap.Warnings {
		if k := warnings.Key(w); w.End.After(ends[k]) {
			ends[k] = w.End
		}
	}
	if err := n.store.ExtendSent(ctx, KindWarning, ends); err != nil {
		return err
	}
	// The warnings poll (every few minutes) also paces the clean-up of
	// messages whose warnings and alerts have all ended.
	return n.Cleanup(ctx)
}

// ProcessAlerts does for the site's own alerts what Process does for
// warnings, and the same way: every subscriber whose concelho is affected
// gets the new or more severe ones, in the same format; then they are
// recorded. The first sweep after a deploy finds only alerts already in the
// state, so it doesn't repeat anything.
func (n *Notifier) ProcessAlerts(ctx context.Context, snap forecast.Snapshot) error {
	prev, err := n.store.AlertState(ctx)
	if err != nil {
		return err
	}
	events := forecast.Diff(prev, snap.Alerts)
	if len(events) > 0 {
		subs, err := n.store.AllSubscriptions(ctx)
		if err != nil {
			return err
		}
		byChat := MatchAlerts(events, snap.Rules, subs)
		if len(byChat) > 0 {
			log.Printf("notify: %d new/escalated alerts, %d chats to notify", len(events), len(byChat))
			msgs := make(map[int64][]Message, len(byChat))
			for chat, ms := range byChat {
				msgs[chat] = Render(NotificationHeader(len(ms)), ms, n.now())
			}
			if err := n.sendAll(ctx, msgs); err != nil {
				return err
			}
		}
	}
	if err := n.store.SaveAlertState(ctx, snap.Alerts, snap.FetchedAt); err != nil {
		return err
	}
	ends := make(map[string]time.Time, len(snap.Alerts))
	for _, a := range snap.Alerts {
		if k := forecast.Key(a); a.End.After(ends[k]) {
			ends[k] = a.End
		}
	}
	return n.store.ExtendSent(ctx, KindAlert, ends)
}

// Cleanup deletes the alert messages whose warnings and alerts have all
// ended or been replaced by a newer message, so a chat doesn't fill up with
// stale "Hoje" and "Em vigor". Past Telegram's deletion limit they're
// edited down to a one-line note per warning instead. Neither makes the
// phone notify.
//
// A message is tried once per pass. A transient failure (network, 429, 5xx)
// ends the pass and leaves the rest for the next poll, rather than retrying
// against a struggling API; a refusal is logged and the message forgotten.
func (n *Notifier) Cleanup(ctx context.Context) error {
	now := n.now()
	done, err := n.store.DoneMessages(ctx, now)
	if err != nil || len(done) == 0 {
		return err
	}
	n.sending.Lock()
	defer n.sending.Unlock()

	deleted, edited := 0, 0
	defer func() {
		if deleted+edited > 0 {
			log.Printf("notify: cleaned up %d ended messages (%d deleted, %d shortened)", deleted+edited, deleted, edited)
		}
	}()
	gone := map[int64]bool{} // chats removed during this pass
	for _, m := range done {
		if gone[m.ChatID] {
			continue
		}
		shortened, err := n.cleanOne(ctx, m, now)
		if err == nil {
			if shortened {
				edited++
			} else {
				deleted++
			}
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case telegram.IsTransient(err):
			log.Printf("notify: clean-up paused until the next poll: %v", err)
			return nil
		case telegram.IsBlocked(err):
			log.Printf("notify: chat %d blocked the bot or is gone; removing it", m.ChatID)
			if _, err := n.store.DeleteChat(ctx, m.ChatID); err != nil {
				log.Printf("notify: remove chat %d: %v", m.ChatID, err)
			}
			gone[m.ChatID] = true
			continue // its messages went with it
		case err != nil && !telegram.IsMessageGone(err):
			log.Printf("notify: chat %d: can't clean up message %d, giving up: %v", m.ChatID, m.MessageID, err)
		}
		if err := n.store.ForgetSent(ctx, m.ChatID, m.MessageID); err != nil {
			return err
		}
	}
	return nil
}

// cleanOne deletes a message, or shortens it when it's too old to delete
// (or Telegram refuses the deletion); shortened says which.
func (n *Notifier) cleanOne(ctx context.Context, m store.SentMessage, now time.Time) (shortened bool, err error) {
	if now.Sub(m.SentAt) < deleteWindow {
		if err := n.sleep(ctx, n.gap); err != nil {
			return false, err
		}
		err := n.sender.DeleteMessage(ctx, m.ChatID, m.MessageID)
		if err == nil || telegram.IsMessageGone(err) || telegram.IsTransient(err) || telegram.IsBlocked(err) {
			return false, err
		}
		// Refused ("can't be deleted"): shorten it instead.
	}
	if err := n.sleep(ctx, n.gap); err != nil {
		return true, err
	}
	return true, n.sender.EditMessageText(ctx, m.ChatID, m.MessageID, FinishedText(m.Items, now), nil)
}

// sendAll sends each chat its messages, in chat order, and remembers them
// for the clean-up.
func (n *Notifier) sendAll(ctx context.Context, byChat map[int64][]Message) error {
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
			id, err := n.send(ctx, chatID, msg.Text)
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
			// Losing track only means this message won't be cleaned up.
			if err := n.store.RecordSent(ctx, chatID, id, n.now(), SentItems(msg.Items)); err != nil {
				log.Printf("notify: chat %d: remember message %d: %v", chatID, id, err)
			}
		}
	}
	log.Printf("notify: sent %d messages, %d failed", sent, failed)
	return nil
}

// send delivers one message, waiting out 429s and retrying transient
// failures a couple of times.
func (n *Notifier) send(ctx context.Context, chatID int64, msg string) (int, error) {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err = n.sleep(ctx, n.gap); err != nil {
			return 0, err
		}
		var id int
		id, err = n.sender.SendMessage(ctx, chatID, msg, nil)
		if err == nil || telegram.IsBlocked(err) {
			return id, err
		}
		wait, is429 := telegram.RetryAfter(err)
		if !is429 {
			wait = time.Duration(attempt) * 2 * time.Second
		}
		if attempt < maxAttempts {
			if err := n.sleep(ctx, wait); err != nil {
				return 0, err
			}
		}
	}
	return 0, err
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
