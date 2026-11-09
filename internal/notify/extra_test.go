package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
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
		{Kind: forecast.New, Alert: alert("serpa", forecast.Dry, ipma.Orange, 28)},
	}
	subs := []store.Subscription{
		{ChatID: 1, Concelho: "beja", MinLevel: ipma.Yellow},
		{ChatID: 1, Concelho: "mertola", MinLevel: ipma.Yellow},
		{ChatID: 2, Concelho: "beja", MinLevel: ipma.Orange},
		{ChatID: 2, Concelho: "mertola", MinLevel: ipma.Orange},
	}
	got := MatchAlerts(evs, subs)
	if len(got[1]) != 2 || got[1][0].Alert.Concelho != "beja" {
		t.Errorf("chat 1 wants Beja and Mértola, red first: %+v", got[1])
	}
	if len(got[2]) != 1 || got[2][0].Alert.Level != ipma.Red {
		t.Errorf("chat 2 (laranja+) wants only the red one: %+v", got[2])
	}
}

func TestFormatAlert(t *testing.T) {
	ev := forecast.Event{Kind: forecast.New, Alert: alert("beja", forecast.Dry, ipma.Orange, 28.5)}
	got := FormatAlert(ev, forecast.DefaultRules)
	for _, want := range []string{"🟠", "<b>Humidade baixa · laranja</b>", "Beja", "sex 06, 15:00–18:00", "mín. 28,5 %"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	ev = forecast.Event{Kind: forecast.Escalated, PrevLevel: ipma.Yellow, Alert: alert("guarda", forecast.Dry, ipma.Red, 17)}
	got = FormatAlert(ev, forecast.DefaultRules)
	for _, want := range []string{"agravado para vermelho</b> (era amarelo)", "Guarda", "sex 06, 15:00–18:00", "mín. 17 %"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
}

func TestRenderAlerts_AlwaysCarriesTheDisclaimer(t *testing.T) {
	var evs []forecast.Event
	for range 120 { // enough to need several messages
		evs = append(evs, forecast.Event{Alert: alert("beja", forecast.Dry, ipma.Yellow, 36)})
	}
	msgs := RenderAlerts("Alertas extra", evs, forecast.DefaultRules, "https://alertas.example")
	if len(msgs) < 2 {
		t.Fatalf("want a split, got %d messages", len(msgs))
	}
	if !strings.Contains(msgs[0], "não são avisos do IPMA") {
		t.Errorf("first message lacks the disclaimer: %q", msgs[0][:200])
	}
	if !strings.HasSuffix(msgs[len(msgs)-1], `<a href="https://alertas.example/">Ver no site</a>`) {
		t.Errorf("last message lacks the link")
	}
	for i, m := range msgs {
		if len(m) > 4096 {
			t.Errorf("message %d is %d long", i, len(m))
		}
	}
}

func TestThresholdsPhrase(t *testing.T) {
	if got := ThresholdsPhrase(forecast.DefaultRules[0]); got != "≤ 40 / 30 / 20 %" {
		t.Errorf("humidity: %q", got)
	}
	if got := ThresholdsPhrase(forecast.Rule{Yellow: 1, Orange: 2.5, Red: 3, Unit: "x"}); got != "≥ 1 / 2,5 / 3 x" {
		t.Errorf("above rule: %q", got)
	}
}

func TestProcessAlerts(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "beja", ipma.Yellow))
	must(t, st.Subscribe(ctx, 2, "beja", ipma.Yellow)) // never opts in
	if _, err := st.SetExtra(ctx, 1, true); err != nil {
		t.Fatal(err)
	}

	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Yellow, 36))))
	if len(fs.sent[1]) != 1 || !strings.Contains(fs.sent[1][0], "Humidade baixa · amarelo") || !strings.Contains(fs.sent[1][0], "não são avisos do IPMA") {
		t.Fatalf("new alert: %v", fs.sent[1])
	}
	if len(fs.sent[2]) != 0 {
		t.Errorf("chat 2 didn't opt in: %v", fs.sent[2])
	}

	// Same alert again, and a wobble down: silent.
	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Yellow, 38.5))))
	must(t, n.ProcessAlerts(ctx, alertSnap()))
	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Yellow, 39.2))))
	if len(fs.sent[1]) != 1 {
		t.Fatalf("repeat notified: %v", fs.sent[1])
	}

	must(t, n.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Red, 18))))
	if len(fs.sent[1]) != 2 || !strings.Contains(fs.sent[1][1], "agravado para vermelho") {
		t.Fatalf("escalation: %v", fs.sent[1])
	}

	// Restart: nothing repeats.
	n2 := New(st, fs, "")
	n2.sleep = n.sleep
	must(t, n2.ProcessAlerts(ctx, alertSnap(alert("beja", forecast.Dry, ipma.Red, 18))))
	if len(fs.sent[1]) != 2 {
		t.Errorf("restart re-notified: %v", fs.sent[1])
	}
}
