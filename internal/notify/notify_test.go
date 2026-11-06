package notify

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/telegram"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 11, 6, 15, 0, 0, 0, time.UTC) // a Friday
)

func warning(area string, level ipma.Level, typ string, startH, endH int) ipma.Warning {
	a, _ := ipma.AreaByID(area)
	return ipma.Warning{
		AreaID: area, AreaName: a.Name, Type: typ, Level: level,
		Start: t0.Add(time.Duration(startH) * time.Hour), End: t0.Add(time.Duration(endH) * time.Hour),
		Text: "Rajadas até 90 km/h.",
	}
}

func newEvent(w ipma.Warning) warnings.Event { return warnings.Event{Kind: warnings.New, Warning: w} }

func TestMatch(t *testing.T) {
	lsb := newEvent(warning("LSB", ipma.Yellow, "Vento", 0, 3))
	pto := newEvent(warning("PTO", ipma.Orange, "Vento", 0, 3))
	far := newEvent(warning("FAR", ipma.Red, "Vento", 0, 3))
	subs := []store.Subscription{
		{ChatID: 1, Concelho: "sintra", MinLevel: ipma.Yellow},
		{ChatID: 1, Concelho: "cascais", MinLevel: ipma.Yellow}, // same area as Sintra
		{ChatID: 2, Concelho: "sintra", MinLevel: ipma.Orange},  // yellow is below their minimum
		{ChatID: 3, Concelho: "lagoa", MinLevel: ipma.Yellow},
		{ChatID: 4, Concelho: "nao-existe", MinLevel: ipma.Yellow},
		{ChatID: 5, Concelho: "funchal", MinLevel: ipma.Yellow}, // islands are gone: stale row, ignored
	}
	got := Match([]warnings.Event{lsb, pto, far}, subs)

	if len(got) != 2 {
		t.Fatalf("want chats 1 and 3, got %v", got)
	}
	if c1 := got[1]; len(c1) != 1 || strings.Join(c1[0].Concelhos, ",") != "Sintra,Cascais" {
		t.Errorf("chat 1: %+v", c1)
	}
	if c3 := got[3]; len(c3) != 1 || c3[0].Warning.AreaID != "FAR" {
		t.Errorf("chat 3: %+v", c3)
	}
}

func TestMatch_SortsBySeverity(t *testing.T) {
	events := []warnings.Event{
		newEvent(warning("LSB", ipma.Yellow, "Vento", 0, 3)),
		newEvent(warning("LSB", ipma.Red, "Precipitação", 5, 8)),
		newEvent(warning("LSB", ipma.Orange, "Trovoada", 1, 3)),
	}
	got := Match(events, []store.Subscription{{ChatID: 1, Concelho: "lisboa", MinLevel: ipma.Yellow}})[1]
	if got[0].Warning.Level != ipma.Red || got[1].Warning.Level != ipma.Orange || got[2].Warning.Level != ipma.Yellow {
		t.Errorf("order: %v %v %v", got[0].Warning.Level, got[1].Warning.Level, got[2].Warning.Level)
	}
}

func TestFormatWarning(t *testing.T) {
	m := Matched{Event: newEvent(warning("LSB", ipma.Orange, "Vento", 0, 9)), Concelhos: []string{"Sintra", "Cascais"}}
	want := "🟠 <b>Aviso laranja · Vento</b>\nDistrito de Lisboa (Sintra e Cascais)\nsex 06, 15:00 → sáb 07, 00:00\nRajadas até 90 km/h."
	if got := FormatWarning(m); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	esc := Matched{
		Event:     warnings.Event{Kind: warnings.Escalated, Warning: warning("FAR", ipma.Red, "Vento", 0, 2), PrevLevel: ipma.Orange},
		Concelhos: []string{"Lagoa"},
	}
	want = "🔴 <b>Agravado para vermelho · Vento</b> (era laranja)\nDistrito de Faro (Lagoa)\nsex 06, 15:00–17:00\nRajadas até 90 km/h."
	if got := FormatWarning(esc); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatWarning_EscapesHTML(t *testing.T) {
	w := warning("LSB", ipma.Yellow, "Vento", 0, 1)
	w.Text = "<script>&"
	if got := FormatWarning(Matched{Event: newEvent(w), Concelhos: []string{"A&B"}}); !strings.Contains(got, "&lt;script&gt;&amp;") || !strings.Contains(got, "A&amp;B") {
		t.Errorf("not escaped: %s", got)
	}
}

func TestRender_LinkAndSplit(t *testing.T) {
	one := []Matched{{Event: newEvent(warning("LSB", ipma.Yellow, "Vento", 0, 1)), Concelhos: []string{"Sintra"}}}
	msgs := Render("", one, "https://alertas.example")
	if len(msgs) != 1 || !strings.Contains(msgs[0], `href="https://alertas.example/?area=LSB"`) {
		t.Errorf("single-area message: %v", msgs)
	}

	// Enough warnings to overflow one message.
	var many []Matched
	for i := range 60 {
		w := warning("LSB", ipma.Yellow, "Vento", i, i+1)
		w.Text = strings.Repeat("x", 100)
		many = append(many, Matched{Event: newEvent(w), Concelhos: []string{"Sintra"}})
	}
	msgs = Render(NotificationHeader(len(many)), many, "https://alertas.example")
	if len(msgs) < 2 {
		t.Fatalf("expected a split, got %d message(s)", len(msgs))
	}
	for _, m := range msgs {
		if len(m) > 4096 {
			t.Errorf("message too long: %d", len(m))
		}
	}
	if !strings.HasPrefix(msgs[0], "<b>60 novos avisos") || !strings.Contains(msgs[len(msgs)-1], "Ver no mapa") {
		t.Error("header must open the first message and the link close the last")
	}
}

// --- Notifier ---

type fakeSender struct {
	mu   sync.Mutex
	sent map[int64][]string
	errs map[int64][]error // queued errors per chat, consumed in order
}

func (f *fakeSender) SendMessage(_ context.Context, chatID int64, html string, _ *telegram.InlineKeyboardMarkup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if q := f.errs[chatID]; len(q) > 0 {
		f.errs[chatID] = q[1:]
		if q[0] != nil {
			return q[0]
		}
	}
	if f.sent == nil {
		f.sent = map[int64][]string{}
	}
	f.sent[chatID] = append(f.sent[chatID], html)
	return nil
}

func newNotifier(t *testing.T) (*Notifier, *store.Store, *fakeSender) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs := &fakeSender{errs: map[int64][]error{}}
	n := New(st, fs, "")
	n.sleep = func(context.Context, time.Duration) error { return nil }
	return n, st, fs
}

func snap(ws ...ipma.Warning) warnings.Snapshot {
	return warnings.Snapshot{FetchedAt: t0, Warnings: ws}
}

func TestProcess_FirstRunWithoutSubscribersSendsNothing(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Orange, "Vento", 0, 3))))
	if len(fs.sent) != 0 {
		t.Errorf("nobody to notify, sent %v", fs.sent)
	}
	// A later subscriber isn't sent the old warning by the notifier (the bot
	// shows current warnings when they subscribe).
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Orange, "Vento", 0, 3))))
	if len(fs.sent) != 0 {
		t.Errorf("already-recorded warning notified: %v", fs.sent)
	}
}

func TestProcess_FirstRunWithEarlySubscriberNotifies(t *testing.T) {
	// Someone subscribed before the first successful poll (IPMA down at
	// startup): they must still hear about the warnings in force.
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Orange, "Vento", 0, 3))))
	if len(fs.sent[1]) != 1 {
		t.Errorf("early subscriber not notified: %v", fs.sent)
	}
}

func TestProcess_NewThenEscalatedThenRestart(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, n.Process(ctx, snap())) // start from an empty feed

	must(t, n.Process(ctx, snap(warning("LSB", ipma.Yellow, "Vento", 0, 3))))
	if len(fs.sent[1]) != 1 || !strings.Contains(fs.sent[1][0], "Aviso amarelo") {
		t.Fatalf("new warning: %v", fs.sent[1])
	}
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Orange, "Vento", 0, 3))))
	if len(fs.sent[1]) != 2 || !strings.Contains(fs.sent[1][1], "Agravado para laranja") {
		t.Fatalf("escalation: %v", fs.sent[1])
	}

	// A new Notifier over the same database (= app restart) stays quiet.
	n2 := New(st, fs, "")
	n2.sleep = n.sleep
	must(t, n2.Process(ctx, snap(warning("LSB", ipma.Orange, "Vento", 0, 3))))
	if len(fs.sent[1]) != 2 {
		t.Errorf("restart re-notified: %v", fs.sent[1])
	}
}

func TestProcess_RetriesAndDropsBlockedChats(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, st.Subscribe(ctx, 2, "sintra", ipma.Yellow))
	must(t, n.Process(ctx, snap()))

	fs.errs[1] = []error{&telegram.APIError{Code: 429, RetryAfter: 1}, errors.New("network blip")} // then succeeds
	fs.errs[2] = []error{&telegram.APIError{Code: 403, Description: "Forbidden: bot was blocked by the user"}}

	must(t, n.Process(ctx, snap(warning("LSB", ipma.Red, "Vento", 0, 3))))
	if len(fs.sent[1]) != 1 {
		t.Errorf("chat 1 should get the message after retries: %v", fs.sent[1])
	}
	subs, _ := st.AllSubscriptions(ctx)
	if len(subs) != 1 || subs[0].ChatID != 1 {
		t.Errorf("blocked chat 2 should be removed, subscriptions: %+v", subs)
	}
}

func TestProcess_CancelledLeavesStateForRetry(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, n.Process(ctx, snap()))

	// Shut down while sending: the reads succeed, the send is interrupted.
	cctx, cancel := context.WithCancel(ctx)
	n.sleep = func(c context.Context, _ time.Duration) error {
		cancel()
		return c.Err()
	}
	if err := n.Process(cctx, snap(warning("LSB", ipma.Red, "Vento", 0, 3))); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation error, got %v", err)
	}
	if len(fs.sent[1]) != 0 {
		t.Fatalf("nothing should have been sent: %v", fs.sent[1])
	}
	n.sleep = func(context.Context, time.Duration) error { return nil }
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Red, "Vento", 0, 3))))
	if len(fs.sent[1]) != 1 {
		t.Errorf("warning interrupted by shutdown should be sent on the next run: %v", fs.sent[1])
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
