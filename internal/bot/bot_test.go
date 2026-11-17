package bot

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/telegram"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

var ctx = context.Background()

// sent is one message the bot sent or edited.
type sent struct {
	chat   int64
	edit   int // message id when edited, 0 when sent
	text   string
	markup *telegram.InlineKeyboardMarkup
}

func (s sent) buttons() map[string]string { // callback data → text
	out := map[string]string{}
	if s.markup != nil {
		for _, r := range s.markup.InlineKeyboard {
			for _, b := range r {
				out[b.CallbackData] = b.Text
			}
		}
	}
	return out
}

type fakeAPI struct {
	mu       sync.Mutex
	out      []sent
	answered []string
	updates  chan []telegram.Update
	offsets  []int64
}

func (f *fakeAPI) GetUpdates(ctx context.Context, offset int64, _ time.Duration) ([]telegram.Update, error) {
	f.mu.Lock()
	f.offsets = append(f.offsets, offset)
	f.mu.Unlock()
	select {
	case u := <-f.updates:
		return u, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *fakeAPI) SendMessage(_ context.Context, chat int64, text string, kb *telegram.InlineKeyboardMarkup) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.out = append(f.out, sent{chat: chat, text: text, markup: kb})
	return 100 + len(f.out), nil // message ids: 101, 102, …
}

func (f *fakeAPI) EditMessageText(_ context.Context, chat int64, msg int, text string, kb *telegram.InlineKeyboardMarkup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.out = append(f.out, sent{chat: chat, edit: msg, text: text, markup: kb})
	return nil
}

func (f *fakeAPI) AnswerCallbackQuery(_ context.Context, id, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = append(f.answered, id)
	return nil
}

func (f *fakeAPI) last(t *testing.T) sent {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.out) == 0 {
		t.Fatal("bot sent nothing")
	}
	return f.out[len(f.out)-1]
}

func (f *fakeAPI) reset() {
	f.mu.Lock()
	f.out = nil
	f.mu.Unlock()
}

type fakeSnaps struct {
	snap warnings.Snapshot
	ok   bool
}

func (f fakeSnaps) Snapshot() (warnings.Snapshot, bool) { return f.snap, f.ok }

type fakeAlerts struct {
	alerts []forecast.Alert
	ok     bool
}

func (f *fakeAlerts) Snapshot() (forecast.Snapshot, bool) {
	return forecast.Snapshot{Rules: forecast.DefaultRules, Alerts: f.alerts}, f.ok
}

const chat = int64(1001)

func newBot(t *testing.T, ws ...ipma.Warning) (*Bot, *fakeAPI, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	api := &fakeAPI{updates: make(chan []telegram.Update, 4)}
	return New(api, st, fakeSnaps{snap: warnings.Snapshot{Warnings: ws}, ok: true}, &fakeAlerts{}), api, st
}

func text(b *Bot, chatType, msg string) {
	b.Handle(ctx, telegram.Update{Message: &telegram.Message{MessageID: 1, Chat: telegram.Chat{ID: chat, Type: chatType}, Text: msg}})
}

func press(b *Bot, data string) {
	b.Handle(ctx, telegram.Update{CallbackQuery: &telegram.CallbackQuery{
		ID: "cb-" + data, Data: data, Message: &telegram.Message{MessageID: 77, Chat: telegram.Chat{ID: chat, Type: "private"}},
	}})
}

func subs(t *testing.T, st *store.Store) []store.Subscription {
	t.Helper()
	s, err := st.Subscriptions(ctx, chat)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func lsbWarning() ipma.Warning {
	now := time.Now()
	return ipma.Warning{AreaID: "LSB", AreaName: "Lisboa", Type: "Vento", Level: ipma.Orange,
		Start: now.Add(-time.Hour), End: now.Add(time.Hour), Text: "Rajadas até 100 km/h."}
}

func TestStartDeepLinkSubscribesAndShowsCurrent(t *testing.T) {
	b, api, st := newBot(t, lsbWarning())
	text(b, "private", "/start sintra")

	if s := subs(t, st); len(s) != 1 || s[0].Concelho != "sintra" || s[0].MinLevel != ipma.Yellow {
		t.Fatalf("subscriptions: %+v", s)
	}
	if len(api.out) != 2 {
		t.Fatalf("want confirmation + current warnings, got %d messages", len(api.out))
	}
	conf := api.out[0]
	if !strings.Contains(conf.text, "<b>Sintra</b>") || !strings.Contains(conf.text, "distrito de Lisboa") {
		t.Errorf("confirmation: %s", conf.text)
	}
	if _, ok := conf.buttons()["lvl:sintra:red"]; !ok {
		t.Errorf("missing level buttons: %v", conf.buttons())
	}
	if cur := api.out[1].text; !strings.Contains(cur, "Aviso laranja · Vento") || !strings.Contains(cur, "(Sintra)") {
		t.Errorf("current warnings: %s", cur)
	}
}

func TestStartWithoutPayloadShowsHelp(t *testing.T) {
	b, api, st := newBot(t)
	text(b, "private", "/start")
	if len(subs(t, st)) != 0 || !strings.Contains(api.last(t).text, "/subscrever") {
		t.Errorf("want help and no subscription, got %q", api.last(t).text)
	}
}

func TestPlainTextSearch(t *testing.T) {
	b, api, st := newBot(t)

	text(b, "private", "evora") // single match: subscribes
	if s := subs(t, st); len(s) != 1 || s[0].Concelho != "evora" {
		t.Fatalf("subscriptions: %+v", s)
	}

	api.reset()
	text(b, "private", "ponte") // Ponte da Barca, de Lima, de Sor: asks which
	bs := api.last(t).buttons()
	if _, ok := bs["sub:ponte-de-lima"]; !ok || len(bs) != 3 {
		t.Errorf("want the three Pontes as buttons, got %v", bs)
	}

	text(b, "private", "funchal") // islands are not covered
	if !strings.Contains(api.last(t).text, "Não encontrei") {
		t.Errorf("island search: %s", api.last(t).text)
	}

	text(b, "private", "xyzzy")
	if !strings.Contains(api.last(t).text, "Não encontrei") {
		t.Errorf("no-match reply: %s", api.last(t).text)
	}

	text(b, "private", "a") // matches far too many
	if !strings.Contains(api.last(t).text, "Escreva mais letras do nome completo") {
		t.Errorf("too-many reply: %s", api.last(t).text)
	}
	if len(subs(t, st)) != 1 {
		t.Error("searches with several results must not subscribe")
	}
}

func TestGroupIgnoresPlainText(t *testing.T) {
	b, api, _ := newBot(t)
	text(b, "group", "sintra")
	if len(api.out) != 0 {
		t.Errorf("bot replied to a plain group message: %+v", api.out)
	}
	text(b, "group", "/ajuda@AlertasBot")
	if len(api.out) != 1 {
		t.Error("bot should answer commands addressed to it in groups")
	}
}

func TestMenuFlow(t *testing.T) {
	b, api, st := newBot(t)

	text(b, "private", "/subscrever") // straight to the 18 districts
	if bs := api.last(t).buttons(); len(bs) != 18 || bs["dis:lisboa"] == "" {
		t.Fatalf("district menu: %v", bs)
	}
	// A button from the old Continente/Madeira/Açores menu, still in a
	// chat, opens the district list too.
	press(b, "reg:acores")
	m := api.last(t)
	if m.edit != 77 || len(m.buttons()) != 18 {
		t.Fatalf("old region button should edit in place to the 18 districts: edit=%d buttons=%d", m.edit, len(m.buttons()))
	}
	press(b, "menu")
	if len(api.last(t).buttons()) != 18 {
		t.Errorf("menu: %v", api.last(t).buttons())
	}
	press(b, "dis:lisboa")
	if _, ok := api.last(t).buttons()["sub:sintra"]; !ok {
		t.Fatalf("Lisboa concelhos: %v", api.last(t).buttons())
	}
	press(b, "sub:sintra")
	press(b, "lvl:sintra:red")
	if s := subs(t, st); len(s) != 1 || s[0].MinLevel != ipma.Red {
		t.Fatalf("subscriptions: %+v", s)
	}
	if !strings.Contains(api.last(t).text, "só vermelho") || api.last(t).buttons()["lvl:sintra:red"] != "✓ Só vermelho" {
		t.Errorf("level confirmation: %s %v", api.last(t).text, api.last(t).buttons())
	}

	if len(api.answered) != 5 {
		t.Errorf("every button press must be answered, got %d of 5", len(api.answered))
	}
}

func TestBadCallbackDataIsHarmless(t *testing.T) {
	b, api, st := newBot(t)
	for _, d := range []string{"lvl:sintra:purple", "sub:nope", "dis:nowhere", "zzz", ""} {
		press(b, d)
	}
	if len(subs(t, st)) != 0 {
		t.Error("bad callbacks created a subscription")
	}
	if len(api.answered) != 5 {
		t.Errorf("all presses answered: %d", len(api.answered))
	}
}

func TestListAndRemove(t *testing.T) {
	b, api, st := newBot(t)
	text(b, "private", "/listar")
	if !strings.Contains(api.last(t).text, "Ainda não segue") {
		t.Errorf("empty list: %s", api.last(t).text)
	}

	text(b, "private", "sintra")
	text(b, "private", "porto")
	text(b, "private", "/listar")
	l := api.last(t)
	if !strings.Contains(l.text, "Sintra — amarelo ou superior") || !strings.Contains(l.text, "Porto") {
		t.Errorf("list: %s", l.text)
	}
	if _, ok := l.buttons()["del:sintra"]; !ok {
		t.Fatalf("remove buttons: %v", l.buttons())
	}
	press(b, "del:sintra")
	if s := subs(t, st); len(s) != 1 || s[0].Concelho != "porto" {
		t.Errorf("after remove: %+v", s)
	}
	if strings.Contains(api.last(t).text, "Sintra") {
		t.Errorf("list not refreshed: %s", api.last(t).text)
	}
}

func TestStopDeletesEverything(t *testing.T) {
	b, api, st := newBot(t)
	text(b, "private", "sintra")
	text(b, "private", "/parar")
	press(b, "stop:no")
	if len(subs(t, st)) != 1 {
		t.Fatal("cancel must not delete")
	}
	press(b, "stop:yes")
	if len(subs(t, st)) != 0 || !strings.Contains(api.last(t).text, "Apaguei") {
		t.Errorf("stop: subs=%v reply=%q", subs(t, st), api.last(t).text)
	}
}

func TestAvisos(t *testing.T) {
	b, api, _ := newBot(t, lsbWarning())
	text(b, "private", "/avisos")
	if !strings.Contains(api.last(t).text, "Ainda não segue") {
		t.Errorf("no subscriptions: %s", api.last(t).text)
	}
	text(b, "private", "porto") // no warning there
	text(b, "private", "/avisos")
	if !strings.Contains(api.last(t).text, "Sem avisos") {
		t.Errorf("no warnings: %s", api.last(t).text)
	}
	text(b, "private", "cascais")
	text(b, "private", "/avisos")
	if got := api.last(t).text; !strings.Contains(got, "Aviso laranja") || !strings.Contains(got, "(Cascais)") {
		t.Errorf("warnings: %s", got)
	}
}

func TestAvisos_IncludesUpcoming(t *testing.T) {
	later := lsbWarning()
	later.Start, later.End = time.Now().Add(20*time.Hour), time.Now().Add(26*time.Hour) // issued ahead, starts later
	over := lsbWarning()
	over.Type, over.Start, over.End = "Nevoeiro", time.Now().Add(-3*time.Hour), time.Now().Add(-time.Hour)
	b, api, _ := newBot(t, later, over)

	// A new subscriber sees it at once: it was issued before they subscribed,
	// so no notification will ever bring it.
	text(b, "private", "cascais")
	sub := api.last(t).text
	if !strings.HasPrefix(sub, "<b>Avisos em vigor e previstos</b>") || !strings.Contains(sub, "Aviso laranja · Vento") {
		t.Errorf("after subscribing, the upcoming warning: %s", sub)
	}
	text(b, "private", "/avisos")
	got := api.last(t).text
	if !strings.HasPrefix(got, "<b>Avisos em vigor e previstos para os seus concelhos</b>") || !strings.Contains(got, "Aviso laranja · Vento") {
		t.Errorf("/avisos lists what starts later too: %s", got)
	}
	if strings.Contains(got, "Em vigor até") {
		t.Errorf("its time line should say when it starts, not that it's in force: %s", got)
	}
	if strings.Contains(sub+got, "Nevoeiro") {
		t.Errorf("an ended warning must not show: %s", got)
	}
}

func TestAvisos_RepliesAreCleanedUpLikeNotifications(t *testing.T) {
	b, api, st := newBot(t, lsbWarning())
	text(b, "private", "cascais") // subscribing shows what's in force
	text(b, "private", "/avisos")
	// Once the warning is over, both replies are due for clean-up; the first
	// was already replaced by the second.
	done, err := st.DoneMessages(ctx, time.Now().Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 2 {
		t.Fatalf("want both replies tracked: %+v (sent %+v)", done, api.out)
	}
	if !done[0].Items[0].Replaced || done[0].Items[0].Kind != "warning" {
		t.Errorf("first reply should be replaced by the second: %+v", done[0])
	}
	if done, _ := st.DoneMessages(ctx, time.Now()); len(done) != 1 {
		t.Errorf("while in force, only the replaced copy is due: %+v", done)
	}
}

func TestAvisos_SaysInForceUntil(t *testing.T) {
	b, api, _ := newBot(t, lsbWarning())
	text(b, "private", "cascais")
	text(b, "private", "/avisos")
	if got := api.last(t).text; !strings.Contains(got, "🕒 Em vigor até ") {
		t.Errorf("the time line should say until when it's in force: %s", got)
	}
}

func TestUnknownCommand(t *testing.T) {
	b, api, _ := newBot(t)
	text(b, "private", "/foo")
	if !strings.HasPrefix(api.last(t).text, "Não conheço esse comando") {
		t.Errorf("got %q", api.last(t).text)
	}
}

func TestRunStoresOffset(t *testing.T) {
	b, api, st := newBot(t)
	api.updates <- []telegram.Update{
		{UpdateID: 500, Message: &telegram.Message{Chat: telegram.Chat{ID: chat, Type: "private"}, Text: "sintra"}},
		{UpdateID: 501, Message: &telegram.Message{Chat: telegram.Chat{ID: chat, Type: "private"}, Text: "/listar"}},
	}
	rctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { b.Run(rctx); close(done) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if v, _ := st.Meta(ctx, offsetKey); v == "502" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("offset not stored")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	// A restarted bot resumes from the stored offset.
	b2 := New(api, st, fakeSnaps{}, nil)
	rctx2, cancel2 := context.WithCancel(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel2() }()
	b2.Run(rctx2)
	api.mu.Lock()
	defer api.mu.Unlock()
	if last := api.offsets[len(api.offsets)-1]; last != 502 {
		t.Errorf("restart polled from offset %d, want 502", last)
	}
}

func TestDistrictsIndex(t *testing.T) {
	total := 0
	for _, d := range districts {
		total += len(d.concelhos)
	}
	if len(districts) != 18 || total != 278 {
		t.Errorf("districts: %d, %d concelhos", len(districts), total)
	}
	for _, d := range districts {
		if len("dis:"+d.slug) > 64 {
			t.Errorf("callback data too long for %s", d.slug)
		}
	}
}

// The site's own alerts (low humidity) are treated like IPMA's warnings:
// no /extra opt-in, listed together, same format, never called IPMA's.
func TestAlertsLikeWarnings(t *testing.T) {
	now := time.Now()
	fog := ipma.Warning{AreaID: "BJA", AreaName: "Beja", Type: "Nevoeiro", Level: ipma.Yellow,
		Start: now.Add(-time.Hour), End: now.Add(time.Hour), Text: "Nevoeiro persistente."}
	b, api, _ := newBot(t, fog)
	b.alerts = &fakeAlerts{ok: true, alerts: []forecast.Alert{{
		Concelho: "beja", Measure: forecast.Dry, Level: ipma.Orange, Value: 26.4,
		Day: now.Format(time.DateOnly), Start: now, End: now.Add(2 * time.Hour),
	}}}

	if _, ok := Commands["extra"]; ok || slices.Contains(CommandOrder, "extra") {
		t.Error("/extra must be gone from the command menu")
	}

	text(b, "private", "/start beja")
	for _, m := range api.out {
		if strings.Contains(m.text, "/extra") {
			t.Errorf("mentions /extra: %q", m.text)
		}
	}
	cur := api.last(t).text
	if !strings.Contains(cur, "<b>Avisos em vigor e previstos</b>") ||
		!strings.Contains(cur, "🟠 <b>Aviso laranja · Humidade baixa</b>") || !strings.Contains(cur, "🟡 <b>Aviso amarelo · Nevoeiro</b>") ||
		strings.Index(cur, "Humidade baixa") > strings.Index(cur, "Nevoeiro") {
		t.Errorf("after subscribing, both in one list, most severe first: %q", cur)
	}
	if strings.Contains(cur, "não são avisos") {
		t.Errorf("no disclaimer any more: %q", cur)
	}

	api.reset()
	text(b, "private", "/avisos")
	if got := api.last(t).text; !strings.Contains(got, "Aviso laranja · Humidade baixa") || !strings.Contains(got, "Aviso amarelo · Nevoeiro") {
		t.Errorf("/avisos: %q", got)
	}

	api.reset()
	text(b, "private", "/listar")
	if got := api.last(t); strings.Contains(got.text, "extra") || got.buttons()["ext:on"] != "" || got.buttons()["ext:off"] != "" {
		t.Errorf("/listar has no opt-in any more: %q %v", got.text, got.buttons())
	}

	text(b, "private", "/extra")
	if !strings.Contains(api.last(t).text, "Não conheço esse comando") {
		t.Errorf("/extra: %q", api.last(t).text)
	}

	// A button from the old /extra screen, still in a chat, opens the list.
	api.reset()
	press(b, "ext:on")
	if got := api.last(t); got.edit != 77 || !strings.Contains(got.text, "Os seus concelhos") {
		t.Errorf("old ext:on button: %+v", got)
	}
}

func TestAlertsTurnedOff(t *testing.T) {
	b, api, _ := newBot(t, lsbWarning())
	b.alerts = nil // FORECAST_INTERVAL=off: only IPMA's warnings
	text(b, "private", "/start sintra")
	if got := api.last(t).text; !strings.Contains(got, "Vento") {
		t.Errorf("warnings still shown without the site's alerts: %q", got)
	}
}
