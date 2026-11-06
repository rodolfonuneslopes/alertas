package forecast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync/atomic"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// Snapshot is the current set of extra alerts.
type Snapshot struct {
	FetchedAt time.Time `json:"fetchedAt"`
	Rules     []Rule    `json:"rules"`
	Alerts    []Alert   `json:"alerts"`
}

type published struct {
	snap Snapshot
	json []byte
}

const (
	// FetchGap spaces requests within a sweep: ~300 files at one per second
	// is a five-minute trickle, every few hours.
	FetchGap = time.Second
	// maxFailuresInARow aborts a sweep when IPMA is clearly down (or the
	// undocumented endpoint moved), instead of trying 300 doomed requests.
	maxFailuresInARow = 5
	minBackoff        = time.Minute
)

// Poller fetches every concelho's forecast once per interval (a "sweep")
// and publishes the alerts they produce.
type Poller struct {
	client   Client
	rules    []Rule
	interval time.Duration
	gap      time.Duration
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error
	onUpdate func(Snapshot)
	current  atomic.Pointer[published]

	points map[int][]Point // by location ID; only touched by the sweeping goroutine
}

// NewPoller returns a Poller; call Run to start it. gap is the pause
// between requests (FetchGap against IPMA, 0 for the mock).
func NewPoller(client Client, rules []Rule, interval, gap time.Duration) *Poller {
	return &Poller{
		client: client, rules: rules, interval: interval, gap: gap,
		now: time.Now, sleep: sleepCtx, points: map[int][]Point{},
	}
}

// OnUpdate registers a callback run after every completed sweep, on the
// poller's goroutine. Set it before calling Run.
func (p *Poller) OnUpdate(f func(Snapshot)) { p.onUpdate = f }

// Rules returns the thresholds in use.
func (p *Poller) Rules() []Rule { return p.rules }

// Run sweeps immediately, then every interval, until ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	backoff := minBackoff
	for {
		started := p.now()
		err := p.Sweep(ctx)
		// The interval runs from the start of one sweep to the next.
		wait := p.interval - p.now().Sub(started)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			wait = min(backoff, p.interval)
			log.Printf("forecast: %v (retrying in %s)", err, wait)
			backoff *= 2
		} else {
			backoff = minBackoff
		}
		if p.sleep(ctx, max(wait, minBackoff)) != nil {
			return
		}
	}
}

// locationIDs lists each forecast point once (a few serve several
// concelhos), in a fixed order.
var locationIDs = func() []int {
	seen := map[int]bool{}
	var ids []int
	for _, c := range ipma.Concelhos {
		if l, ok := LocationFor(c); ok && !seen[l.ID] {
			seen[l.ID] = true
			ids = append(ids, l.ID)
		}
	}
	slices.Sort(ids)
	return ids
}()

// Sweep fetches every location once, then publishes a new snapshot. A
// location that fails keeps its previous forecast.
func (p *Poller) Sweep(ctx context.Context) error {
	failed, inARow := 0, 0
	var firstErr error
	for i, id := range locationIDs {
		if i > 0 {
			if err := p.sleep(ctx, p.gap); err != nil {
				return err
			}
		}
		pts, err := p.client.Forecast(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed++
			inARow++
			if firstErr == nil {
				firstErr = err
			}
			if inARow >= maxFailuresInARow {
				return fmt.Errorf("sweep aborted after %d failures in a row: %w", inARow, err)
			}
			continue
		}
		inARow = 0
		p.points[id] = pts
	}
	if len(p.points) == 0 {
		return errors.Join(errors.New("no forecasts fetched"), firstErr)
	}
	snap := p.publish()
	if failed > 0 {
		log.Printf("forecast: %d of %d locations failed (first: %v)", failed, len(locationIDs), firstErr)
	}
	log.Printf("forecast: %d extra alerts from %d locations", len(snap.Alerts), len(p.points))
	if p.onUpdate != nil {
		p.onUpdate(snap)
	}
	return nil
}

func (p *Poller) publish() Snapshot {
	now := p.now()
	alerts := []Alert{}
	for _, c := range ipma.Concelhos {
		if l, ok := LocationFor(c); ok {
			alerts = append(alerts, Evaluate(c, p.points[l.ID], p.rules, now)...)
		}
	}
	SortAlerts(alerts)
	snap := Snapshot{FetchedAt: now.UTC(), Rules: p.rules, Alerts: alerts}
	b, err := json.Marshal(snap)
	if err != nil {
		// Only plain types inside; a failure here is a programming error.
		panic(fmt.Sprintf("marshal forecast snapshot: %v", err))
	}
	p.current.Store(&published{snap: snap, json: b})
	return snap
}

// SnapshotJSON returns the latest snapshot as JSON, or false before the
// first sweep has finished.
func (p *Poller) SnapshotJSON() ([]byte, bool) {
	cur := p.current.Load()
	if cur == nil {
		return nil, false
	}
	return cur.json, true
}

// Snapshot returns the latest snapshot, or false before the first sweep
// has finished. Callers must not modify it.
func (p *Poller) Snapshot() (Snapshot, bool) {
	cur := p.current.Load()
	if cur == nil {
		return Snapshot{}, false
	}
	return cur.snap, true
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
