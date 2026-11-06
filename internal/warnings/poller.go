// Package warnings keeps the current set of IPMA warnings: a background
// poller fetches the feed on a fixed interval and publishes an immutable
// snapshot that HTTP handlers (and later the notifier) read.
package warnings

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// Snapshot is the set of relevant warnings at one point in time: not green,
// and not already over.
type Snapshot struct {
	FetchedAt time.Time      `json:"fetchedAt"`
	Warnings  []ipma.Warning `json:"warnings"`
}

type published struct {
	snap Snapshot
	json []byte // pre-serialized, so each HTTP request is a plain byte copy
}

// minBackoff is the first retry delay after a failed poll. It doubles on each
// further failure, capped at the normal interval, so a struggling upstream
// never sees more than one request per interval from us.
const minBackoff = 30 * time.Second

// Poller fetches the IPMA feed every interval. All IPMA traffic goes through
// it: page views never trigger upstream calls.
type Poller struct {
	client   ipma.Client
	interval time.Duration
	now      func() time.Time
	current  atomic.Pointer[published]
	onUpdate func(Snapshot)
}

// NewPoller returns a Poller; call Run to start it.
func NewPoller(client ipma.Client, interval time.Duration) *Poller {
	return &Poller{client: client, interval: interval, now: time.Now}
}

// OnUpdate registers a callback run after every successful poll, on the
// poller's goroutine. Set it before calling Run.
func (p *Poller) OnUpdate(f func(Snapshot)) { p.onUpdate = f }

// Run polls immediately, then every interval, until ctx is cancelled. A
// failed poll keeps the last good snapshot and retries with backoff.
func (p *Poller) Run(ctx context.Context) {
	backoff := minBackoff
	for {
		wait := p.interval
		if err := p.Poll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("warnings poll failed (retrying in %s): %v", min(backoff, p.interval), err)
			wait = min(backoff, p.interval)
			backoff *= 2
		} else {
			backoff = minBackoff
		}

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// Poll fetches the feed once and publishes a new snapshot.
func (p *Poller) Poll(ctx context.Context) error {
	ws, err := p.client.Warnings(ctx)
	if err != nil {
		return err
	}
	now := p.now()
	snap := Snapshot{FetchedAt: now.UTC(), Warnings: Relevant(ws, now)}
	b, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("marshal snapshot: %w", err)
	}
	p.current.Store(&published{snap: snap, json: b})
	if p.onUpdate != nil {
		p.onUpdate(snap)
	}
	return nil
}

// SnapshotJSON returns the latest snapshot as JSON, or false before the first
// successful poll.
func (p *Poller) SnapshotJSON() ([]byte, bool) {
	cur := p.current.Load()
	if cur == nil {
		return nil, false
	}
	return cur.json, true
}

// Snapshot returns the latest snapshot, or false before the first successful
// poll. Callers must not modify the returned slice.
func (p *Poller) Snapshot() (Snapshot, bool) {
	cur := p.current.Load()
	if cur == nil {
		return Snapshot{}, false
	}
	return cur.snap, true
}

// Relevant drops green placeholders (the feed has one per area and type,
// with no text) and warnings that have already ended.
func Relevant(ws []ipma.Warning, now time.Time) []ipma.Warning {
	out := make([]ipma.Warning, 0, len(ws))
	for _, w := range ws {
		if w.Level.Rank() == 0 || !w.End.After(now) {
			continue
		}
		out = append(out, w)
	}
	return out
}
