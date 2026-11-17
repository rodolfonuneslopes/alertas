package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

func alert(concelho string, m forecast.Measure, level ipma.Level, value float64) forecast.Alert {
	return forecast.Alert{
		Concelho: concelho, Measure: m, Level: level, Value: value,
		Day: t0.Format(time.DateOnly), Start: t0, End: t0.Add(3 * time.Hour), Expires: t0.Add(9 * time.Hour),
	}
}

func alertSnap(as ...forecast.Alert) forecast.Snapshot {
	return forecast.Snapshot{FetchedAt: t0, Rules: forecast.DefaultRules, Alerts: as}
}

func TestMatchAlerts(t *testing.T) {
	evs := []forecast.Event{
		{Kind: forecast.New, Alert: alert("mertola", forecast.Dry, ipma.Yellow, 36)},
		{Kind: forecast.New, Alert: alert("beja", forecast.Dry, ipma.Red, 15)},
		{Kind: forecast.Escalated, PrevLevel: ipma.Yellow, Alert: alert("serpa", forecast.Dry, ipma.Orange, 28)},
	}
	subs := []store.Subscription{
		{ChatID: 1, Concelho: "beja", MinLevel: ipma.Yellow},
		{ChatID: 1, Concelho: "mertola", MinLevel: ipma.Yellow},
		{ChatID: 2, Concelho: "beja", MinLevel: ipma.Orange},
		{ChatID: 2, Concelho: "mertola", MinLevel: ipma.Orange}, // yellow is below their minimum
		{ChatID: 3, Concelho: "serpa", MinLevel: ipma.Yellow},
		{ChatID: 4, Concelho: "moura", MinLevel: ipma.Yellow}, // same district, other concelho: nothing
	}
	got := MatchAlerts(evs, forecast.DefaultRules, subs)

	if len(got[1]) != 2 || got[1][0].Concelhos[0] != "Beja" || got[1][1].Concelhos[0] != "Mértola" {
		t.Errorf("chat 1 wants Beja and Mértola, red first: %+v", got[1])
	}
	if len(got[2]) != 1 || got[2][0].Warning.Level != ipma.Red {
		t.Errorf("chat 2 (laranja+) wants only the red one: %+v", got[2])
	}
	if _, ok := got[4]; ok {
		t.Errorf("alerts are per concelho, not per district: %+v", got[4])
	}
	// The warning shape: district as area, rule name as type, value as text.
	w := got[1][0].Warning
	want := ipma.Warning{
		AreaID: "BJA", AreaName: "Beja", Type: "Humidade baixa", Level: ipma.Red,
		Start: t0, End: t0.Add(3 * time.Hour), Text: "Valores mínimos previstos: Beja 15 %.",
	}
	if w != want {
		t.Errorf("got  %+v\nwant %+v", w, want)
	}
	if e := got[3][0]; e.Kind != warnings.Escalated || e.PrevLevel != ipma.Yellow {
		t.Errorf("escalation lost: %+v", e)
	}
}

func TestAlertsLookLikeWarnings(t *testing.T) {
	subs := []store.Subscription{{ChatID: 1, Concelho: "beja", MinLevel: ipma.Yellow}}
	ms := MatchAlerts([]forecast.Event{{Kind: forecast.New, Alert: alert("beja", forecast.Dry, ipma.Orange, 28.5)}}, forecast.DefaultRules, subs)[1]
	want := "🟠 <b>Aviso laranja · Humidade baixa</b>\nDistrito de Beja (Beja)\n🕒 Hoje, das 15:00 às 18:00\nValores mínimos previstos: Beja 28,5 %."
	if got := FormatWarning(ms[0], morning); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	esc := []forecast.Event{{Kind: forecast.Escalated, PrevLevel: ipma.Yellow, Alert: alert("beja", forecast.Dry, ipma.Red, 17)}}
	ms = MatchAlerts(esc, forecast.DefaultRules, subs)[1]
	if got := FormatWarning(ms[0], morning); !strings.HasPrefix(got, "🔴 <b>Agravado para vermelho · Humidade baixa</b> (era amarelo)\n") {
		t.Errorf("escalation: %q", got)
	}
}

func TestCurrent_MixesWarningsAndAlerts(t *testing.T) {
	subs := []store.Subscription{{ChatID: 1, Concelho: "beja", MinLevel: ipma.Yellow}}
	ws := []ipma.Warning{warning("BJA", ipma.Yellow, "Nevoeiro", 0, 3), warning("LSB", ipma.Red, "Vento", 0, 3)}
	as := []forecast.Alert{alert("beja", forecast.Dry, ipma.Orange, 25), alert("serpa", forecast.Dry, ipma.Red, 15)}
	now := t0.Add(time.Hour)
	got := Current(ws, as, forecast.DefaultRules, subs, 1, now)
	if len(got) != 2 || got[0].Warning.Type != "Humidade baixa" || got[1].Warning.Type != "Nevoeiro" {
		t.Errorf("want Beja's humidity (orange) then fog (yellow): %+v", got)
	}
	if got := Current(ws, nil, nil, subs, 1, now); len(got) != 1 {
		t.Errorf("without alerts, the warnings alone: %+v", got)
	}
}

func TestCurrent_EverythingNotEnded(t *testing.T) {
	subs := []store.Subscription{{ChatID: 1, Concelho: "beja", MinLevel: ipma.Yellow}}
	ws := []ipma.Warning{
		warning("BJA", ipma.Yellow, "Nevoeiro", -1, 2), // in force
		warning("BJA", ipma.Red, "Vento", 5, 9),        // issued ahead: starts later
		warning("BJA", ipma.Orange, "Chuva", -5, -1),   // over
	}
	later := alert("beja", forecast.Dry, ipma.Orange, 25)
	later.Start, later.End = t0.Add(20*time.Hour), t0.Add(24*time.Hour)
	got := Current(ws, []forecast.Alert{later}, forecast.DefaultRules, subs, 1, t0)
	var types []string
	for _, m := range got {
		types = append(types, m.Warning.Type)
	}
	if strings.Join(types, ",") != "Vento,Humidade baixa,Nevoeiro" {
		t.Errorf("want in force and upcoming, most severe first, not the ended one: %v", types)
	}
	// Ending exactly now is over.
	if got := Current([]ipma.Warning{warning("BJA", ipma.Yellow, "Chuva", -1, 0)}, nil, nil, subs, 1, t0); len(got) != 0 {
		t.Errorf("boundary: %+v", got)
	}
}

func TestProcessAlerts(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "beja", ipma.Yellow))
	must(t, st.Subscribe(ctx, 2, "beja", ipma.Yellow))
	must(t, st.Subscribe(ctx, 3, "serpa", ipma.Yellow))

	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Yellow, 36))))
	for _, chat := range []int64{1, 2} { // no opt-in: every subscriber
		if len(fs.sent[chat]) != 1 || !strings.Contains(fs.sent[chat][0], "Aviso amarelo · Humidade baixa") {
			t.Fatalf("chat %d: %v", chat, fs.sent[chat])
		}
		if strings.Contains(fs.sent[chat][0], "IPMA") {
			t.Errorf("the site's alerts must not be attributed to IPMA: %q", fs.sent[chat][0])
		}
	}
	if len(fs.sent[3]) != 0 {
		t.Errorf("chat 3 follows Serpa, not Beja: %v", fs.sent[3])
	}

	// Same alert again, and a wobble down: silent.
	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Yellow, 38.5))))
	must(t, n.ProcessAlerts(ctx, alertSnap()))
	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Yellow, 39.2))))
	if len(fs.sent[1]) != 1 {
		t.Fatalf("repeat notified: %v", fs.sent[1])
	}

	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Red, 18))))
	if len(fs.sent[1]) != 2 || !strings.Contains(fs.sent[1][1], "Agravado para vermelho · Humidade baixa") {
		t.Fatalf("escalation: %v", fs.sent[1])
	}

	// Several new ones at once share the "N novos avisos" header, like warnings.
	must(t, st.Subscribe(ctx, 1, "serpa", ipma.Yellow))
	must(t, st.Subscribe(ctx, 1, "moura", ipma.Yellow))
	all := alertSnap(alert("beja", forecast.Dry, ipma.Red, 18),
		alert("serpa", forecast.Dry, ipma.Orange, 26), alert("moura", forecast.Dry, ipma.Yellow, 35))
	must(t, n.ProcessAlerts(ctx, all))
	if len(fs.sent[1]) != 3 || !strings.HasPrefix(fs.sent[1][2], "<b>2 novos avisos</b>\n\n🟠 <b>Aviso laranja · Humidade baixa</b>") {
		t.Fatalf("two new alerts in one message, most severe first: %v", fs.sent[1])
	}

	// Restart: nothing repeats.
	before := len(fs.sent[1])
	n2 := New(st, fs)
	n2.sleep, n2.now = n.sleep, n.now
	must(t, n2.ProcessAlerts(ctx, all))
	if len(fs.sent[1]) != before {
		t.Errorf("restart re-notified: %v", fs.sent[1][before:])
	}
}

func TestNotificationHeader(t *testing.T) {
	if h := NotificationHeader(1); h != "" {
		t.Errorf("one warning needs no header: %q", h)
	}
	if h := NotificationHeader(3); h != "<b>3 novos avisos</b>" {
		t.Errorf("got %q (must not say IPMA: it can include the site's own alerts)", h)
	}
}
