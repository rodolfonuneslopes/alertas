package warnings

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

type fakeClient struct {
	ws  []ipma.Warning
	err error
}

func (f *fakeClient) Warnings(context.Context) ([]ipma.Warning, error) { return f.ws, f.err }

var now = time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

func w(area string, level ipma.Level, start, end time.Duration) ipma.Warning {
	return ipma.Warning{AreaID: area, Level: level, Type: "Vento", Start: now.Add(start), End: now.Add(end)}
}

func newTestPoller(c ipma.Client) *Poller {
	p := NewPoller(c, time.Minute)
	p.now = func() time.Time { return now }
	return p
}

func TestRelevant_DropsGreenAndEnded(t *testing.T) {
	in := []ipma.Warning{
		w("LSB", ipma.Yellow, -time.Hour, time.Hour),    // active: keep
		w("PTO", ipma.Orange, 2*time.Hour, 5*time.Hour), // future: keep
		w("FAR", ipma.Green, -time.Hour, 48*time.Hour),  // green: drop
		w("BJA", ipma.Red, -5*time.Hour, -time.Hour),    // ended: drop
		w("EVR", ipma.Yellow, -2*time.Hour, 0),          // ends right now: drop
		w("GDA", ipma.Level("weird"), 0, time.Hour),     // unknown level: drop
	}
	got := Relevant(in, now)
	if len(got) != 2 || got[0].AreaID != "LSB" || got[1].AreaID != "PTO" {
		t.Errorf("got %+v", got)
	}
}

func TestPoll_PublishesSnapshot(t *testing.T) {
	c := &fakeClient{ws: []ipma.Warning{w("LSB", ipma.Yellow, 0, time.Hour), w("FAR", ipma.Green, 0, time.Hour)}}
	p := newTestPoller(c)

	if _, ok := p.SnapshotJSON(); ok {
		t.Fatal("snapshot available before first poll")
	}
	var updates int
	p.OnUpdate(func(Snapshot) { updates++ })

	if err := p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, ok := p.SnapshotJSON()
	if !ok {
		t.Fatal("no snapshot after successful poll")
	}
	var snap Snapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Warnings) != 1 || !snap.FetchedAt.Equal(now) {
		t.Errorf("unexpected snapshot: %+v", snap)
	}
	if updates != 1 {
		t.Errorf("OnUpdate called %d times, want 1", updates)
	}
}

func TestPoll_EmptyFeedSerializesAsEmptyArray(t *testing.T) {
	p := newTestPoller(&fakeClient{ws: nil})
	if err := p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, _ := p.SnapshotJSON()
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(b, &raw)
	if string(raw["warnings"]) != "[]" {
		t.Errorf(`want "warnings":[] so the frontend can iterate, got %s`, raw["warnings"])
	}
}

func TestPoll_ErrorKeepsLastGoodSnapshot(t *testing.T) {
	c := &fakeClient{ws: []ipma.Warning{w("LSB", ipma.Red, 0, time.Hour)}}
	p := newTestPoller(c)
	if err := p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, _ := p.SnapshotJSON()

	c.err = errors.New("upstream down")
	if err := p.Poll(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	after, ok := p.SnapshotJSON()
	if !ok || string(after) != string(before) {
		t.Error("failed poll replaced the last good snapshot")
	}
}

func TestRun_StopsOnCancel(t *testing.T) {
	p := newTestPoller(&fakeClient{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
