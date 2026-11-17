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
	t0  = time.Date(2026, 11, 6, 15, 0, 0, 0, time.UTC) // a Friday; Lisbon is on UTC in November
	// morning is when the tests' messages are written: earlier the same day.
	morning = t0.Add(-5 * time.Hour)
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
	want := "🟠 <b>Aviso laranja · Vento</b>\nDistrito de Lisboa (Sintra e Cascais)\n🕒 Hoje às 15:00 até amanhã às 00:00\nRajadas até 90 km/h."
	if got := FormatWarning(m, morning); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	esc := Matched{
		Event:     warnings.Event{Kind: warnings.Escalated, Warning: warning("FAR", ipma.Red, "Vento", 0, 2), PrevLevel: ipma.Orange},
		Concelhos: []string{"Lagoa"},
	}
	want = "🔴 <b>Agravado para vermelho · Vento</b> (era laranja)\nDistrito de Faro (Lagoa)\n🕒 Hoje, das 15:00 às 17:00\nRajadas até 90 km/h."
	if got := FormatWarning(esc, morning); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatWindow(t *testing.T) {
	h := func(hours int) time.Time { return t0.Add(time.Duration(hours) * time.Hour) }
	utc := func(s string) time.Time {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			panic(err)
		}
		return t
	}
	cases := []struct {
		name            string
		start, end, now time.Time
		want            string
	}{
		{"later today", h(0), h(3), morning, "🕒 Hoje, das 15:00 às 18:00"},
		{"tomorrow, with the date", h(24), h(30), morning, "🕒 Amanhã (sáb 07), das 15:00 às 21:00"},
		{"further ahead", h(42), h(45), morning, "🕒 Dom 08, das 09:00 às 12:00"},
		{"across midnight", h(7), h(15), morning, "🕒 Hoje às 22:00 até amanhã às 06:00"},
		{"across midnight, from tomorrow", h(31), h(39), morning, "🕒 Amanhã (sáb 07) às 22:00 até dom 08 às 06:00"},
		{"in force", h(-6), h(3), morning, "🕒 Em vigor até às 18:00"},
		{"in force until tomorrow", h(-6), h(15), morning, "🕒 Em vigor até amanhã às 06:00"},
		{"in force until later", h(-6), h(45), morning, "🕒 Em vigor até dom 08 às 12:00"},
		{"starting exactly now", h(0), h(3), t0, "🕒 Em vigor até às 18:00"},
		{"one o'clock is singular", h(10), h(12), morning, "🕒 Amanhã (sáb 07), da 01:00 às 03:00"},
		{"summer time", utc("2026-07-01T12:00:00Z"), utc("2026-07-01T15:00:00Z"), utc("2026-07-01T08:00:00Z"), "🕒 Hoje, das 13:00 às 16:00"},
		// 23:30 UTC is already the next day in Lisbon (summer time).
		{"today is Lisbon's today", utc("2026-07-02T10:00:00Z"), utc("2026-07-02T12:00:00Z"), utc("2026-07-01T23:30:00Z"), "🕒 Hoje, das 11:00 às 13:00"},
		{"over the new year", utc("2027-01-01T10:00:00Z"), utc("2027-01-01T12:00:00Z"), utc("2026-12-31T10:00:00Z"), "🕒 Amanhã (sex 01), das 10:00 às 12:00"},
	}
	for _, c := range cases {
		if got := formatWindow(c.start, c.end, c.now); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFormatWarning_EscapesHTML(t *testing.T) {
	w := warning("LSB", ipma.Yellow, "Vento", 0, 1)
	w.Text = "<script>&"
	if got := FormatWarning(Matched{Event: newEvent(w), Concelhos: []string{"A&B"}}, morning); !strings.Contains(got, "&lt;script&gt;&amp;") || !strings.Contains(got, "A&amp;B") {
		t.Errorf("not escaped: %s", got)
	}
}

func TestRender_NoLinkAndSplit(t *testing.T) {
	one := []Matched{{Event: newEvent(warning("LSB", ipma.Yellow, "Vento", 0, 1)), Concelhos: []string{"Sintra"}}}
	msgs := Render("", one, morning)
	if len(msgs) != 1 || strings.Contains(msgs[0].Text, "href") || strings.Contains(msgs[0].Text, "Ver no mapa") || len(msgs[0].Items) != 1 {
		t.Errorf("one warning, no link to the site: %v", msgs)
	}

	// Enough warnings to overflow one message.
	var many []Matched
	for i := range 60 {
		w := warning("LSB", ipma.Yellow, "Vento", i, i+1)
		w.Text = strings.Repeat("x", 100)
		many = append(many, Matched{Event: newEvent(w), Concelhos: []string{"Sintra"}})
	}
	msgs = Render(NotificationHeader(len(many)), many, morning)
	if len(msgs) < 2 {
		t.Fatalf("expected a split, got %d message(s)", len(msgs))
	}
	items := 0
	for _, m := range msgs {
		if len(m.Text) > 4096 {
			t.Errorf("message too long: %d", len(m.Text))
		}
		// Each message knows exactly the warnings it holds, in order.
		for _, it := range m.Items {
			if it.Warning.Start != many[items].Warning.Start {
				t.Fatalf("item %d out of place", items)
			}
			items++
		}
		if strings.Count(m.Text, "Aviso amarelo") != len(m.Items) {
			t.Errorf("text has %d warnings, items say %d", strings.Count(m.Text, "Aviso amarelo"), len(m.Items))
		}
	}
	if items != len(many) {
		t.Errorf("%d items across messages, want %d", items, len(many))
	}
	if !strings.HasPrefix(msgs[0].Text, "<b>60 novos avisos") {
		t.Error("header must open the first message")
	}
}

// --- Notifier ---

type fakeSender struct {
	mu   sync.Mutex
	sent map[int64][]string
	errs map[int64][]error // queued errors per chat, consumed in order

	// Clean-up: message ids are 1, 2, … per chat, in sending order.
	deleted   map[int64][]int
	edited    map[int64]map[int]string
	cleanErrs []error // queued errors for deletes and edits, in order
	cleanOps  int
}

func (f *fakeSender) SendMessage(_ context.Context, chatID int64, html string, _ *telegram.InlineKeyboardMarkup) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if q := f.errs[chatID]; len(q) > 0 {
		f.errs[chatID] = q[1:]
		if q[0] != nil {
			return 0, q[0]
		}
	}
	if f.sent == nil {
		f.sent = map[int64][]string{}
	}
	f.sent[chatID] = append(f.sent[chatID], html)
	return len(f.sent[chatID]), nil
}

func (f *fakeSender) cleanErr() error {
	f.cleanOps++
	if len(f.cleanErrs) == 0 {
		return nil
	}
	err := f.cleanErrs[0]
	f.cleanErrs = f.cleanErrs[1:]
	return err
}

func (f *fakeSender) DeleteMessage(_ context.Context, chatID int64, id int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.cleanErr(); err != nil {
		return err
	}
	if f.deleted == nil {
		f.deleted = map[int64][]int{}
	}
	f.deleted[chatID] = append(f.deleted[chatID], id)
	return nil
}

func (f *fakeSender) EditMessageText(_ context.Context, chatID int64, id int, html string, _ *telegram.InlineKeyboardMarkup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.cleanErr(); err != nil {
		return err
	}
	if f.edited == nil {
		f.edited = map[int64]map[int]string{}
	}
	if f.edited[chatID] == nil {
		f.edited[chatID] = map[int]string{}
	}
	f.edited[chatID][id] = html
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
	n := New(st, fs)
	n.now = func() time.Time { return morning }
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
	n2 := New(st, fs)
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
