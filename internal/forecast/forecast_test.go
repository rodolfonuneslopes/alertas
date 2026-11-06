package forecast

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

func rule(m Measure) Rule {
	for _, r := range DefaultRules {
		if r.Measure == m {
			return r
		}
	}
	panic("no rule " + m)
}

func TestRuleLevel(t *testing.T) {
	cases := []struct {
		m    Measure
		v    float64
		want ipma.Level
	}{
		{Heat, 34.9, ipma.Green}, {Heat, 35, ipma.Yellow}, {Heat, 38, ipma.Orange}, {Heat, 39.9, ipma.Orange}, {Heat, 40, ipma.Red}, {Heat, 45, ipma.Red},
		{Cold, 7.1, ipma.Green}, {Cold, 7, ipma.Yellow}, {Cold, 4.1, ipma.Yellow}, {Cold, 4, ipma.Orange}, {Cold, 0.1, ipma.Orange}, {Cold, 0, ipma.Red}, {Cold, -4, ipma.Red},
		{Dry, 41, ipma.Green}, {Dry, 40, ipma.Yellow}, {Dry, 30, ipma.Orange}, {Dry, 20, ipma.Red},
	}
	for _, c := range cases {
		if got := rule(c.m).Level(c.v); got != c.want {
			t.Errorf("%s %v: got %s, want %s", c.m, c.v, got, c.want)
		}
	}
}

func TestDefaultRulesAreValid(t *testing.T) {
	for _, r := range DefaultRules {
		if err := r.validate(); err != nil {
			t.Error(err)
		}
	}
}

func TestLoadRules(t *testing.T) {
	write := func(s string) string {
		p := filepath.Join(t.TempDir(), "rules.json")
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	rules, err := LoadRules(write(`[{"measure":"frio","name":"Frio","unit":"°C","below":true,"yellow":3,"orange":0,"red":-3}]`))
	if err != nil || len(rules) != 1 || rules[0].Yellow != 3 || !rules[0].Below {
		t.Fatalf("valid file: %+v, %v", rules, err)
	}
	bad := map[string]string{
		"wrong order":     `[{"measure":"calor","name":"Calor","yellow":40,"orange":38,"red":35}]`,
		"unknown measure": `[{"measure":"vento","name":"Vento","yellow":1,"orange":2,"red":3}]`,
		"duplicate":       `[{"measure":"calor","name":"A","yellow":1,"orange":2,"red":3},{"measure":"calor","name":"B","yellow":1,"orange":2,"red":3}]`,
		"empty":           `[]`,
		"not json":        `calor: 35`,
	}
	for name, s := range bad {
		if _, err := LoadRules(write(s)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestDecodeSample(t *testing.T) {
	f, err := os.Open("../../testdata/forecast_aggregate.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pts, err := Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 71 {
		t.Fatalf("want the 71 hourly rows, got %d", len(pts))
	}
	first := pts[0]
	if !first.Time.Equal(time.Date(2026, 11, 6, 2, 0, 0, 0, time.UTC)) || first.Temp != 12.3 || first.Humidity != 81.5 {
		t.Errorf("first point: %+v", first)
	}
}

func TestDecodeLenient(t *testing.T) {
	pts, err := Decode(strings.NewReader(`[
		{"idPeriodo":1,"dataPrev":"2026-11-06T10:00:00","tMed":"12.5","hR":45},
		{"idPeriodo":1,"dataPrev":"2026-11-06T11:00:00","tMed":"-99.0"},
		{"idPeriodo":1,"dataPrev":"garbage","tMed":"1"},
		{"idPeriodo":24,"dataPrev":"2026-11-06T00:00:00","tMin":"3"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].Temp != 12.5 || pts[0].Humidity != 45 {
		t.Fatalf("got %+v", pts)
	}
	if !math.IsNaN(pts[1].Temp) || !math.IsNaN(pts[1].Humidity) {
		t.Errorf("-99 and missing should be NaN: %+v", pts[1])
	}
	if _, err := Decode(strings.NewReader(`[{"idPeriodo":24,"dataPrev":"2026-11-06T00:00:00"}]`)); err == nil {
		t.Error("a file without hourly rows should be an error (format changed?)")
	}
	if _, err := Decode(strings.NewReader(`{"error":"x"}`)); err == nil {
		t.Error("non-array should be an error")
	}
}

// hours builds hourly points from start with the given temperatures and a
// fixed humidity.
func hours(start time.Time, temps ...float64) []Point {
	out := make([]Point, len(temps))
	for i, v := range temps {
		out[i] = Point{Time: start.Add(time.Duration(i) * time.Hour), Temp: v, Humidity: 80}
	}
	return out
}

func concelho(t *testing.T, id string) ipma.Concelho {
	c, ok := ipma.ConcelhoByID(id)
	if !ok {
		t.Fatalf("no concelho %q", id)
	}
	return c
}

func TestEvaluate(t *testing.T) {
	beja := concelho(t, "beja")
	day := time.Date(2026, 7, 10, 10, 0, 0, 0, time.UTC) // 11:00 in Lisbon (summer)
	pts := hours(day, 33, 35.5, 38.2, 36, 34, math.NaN())
	now := day.Add(-time.Hour)

	got := Evaluate(beja, pts, DefaultRules, now)
	if len(got) != 1 {
		t.Fatalf("want one heat alert, got %+v", got)
	}
	a := got[0]
	if a.Measure != Heat || a.Level != ipma.Orange || a.Value != 38.2 || a.Day != "2026-07-10" || a.Concelho != "beja" {
		t.Errorf("alert: %+v", a)
	}
	if !a.Start.Equal(day.Add(time.Hour)) || !a.End.Equal(day.Add(4*time.Hour)) {
		t.Errorf("window %s–%s, want the 35.5..36 hours", a.Start, a.End)
	}
	if want := time.Date(2026, 7, 10, 23, 0, 0, 0, time.UTC); !a.Expires.Equal(want) {
		t.Errorf("expires %s, want local midnight %s", a.Expires, want)
	}

	// Hours that have ended don't count: by 13:00 UTC the 38.2 hour is over.
	later := Evaluate(beja, pts, DefaultRules, day.Add(3*time.Hour))
	if len(later) != 1 || later[0].Level != ipma.Yellow || later[0].Value != 36 {
		t.Errorf("after the peak: %+v", later)
	}
}

func TestEvaluate_DaysAreLocal(t *testing.T) {
	// 23:00–01:00 UTC is 22:00–00:00 in the Azores (winter, UTC-1): one
	// local day. In Lisbon (UTC in winter) it spans two.
	start := time.Date(2026, 1, 10, 23, 0, 0, 0, time.UTC)
	pts := hours(start, 4, 4)
	now := start.Add(-time.Hour)
	if got := Evaluate(concelho(t, "horta"), pts, DefaultRules, now); len(got) != 1 || got[0].Day != "2026-01-10" {
		t.Errorf("Azores: %+v", got)
	}
	if got := Evaluate(concelho(t, "lisboa"), pts, DefaultRules, now); len(got) != 2 {
		t.Errorf("Lisbon: want two days, got %+v", got)
	}
}

func TestEvaluate_Humidity(t *testing.T) {
	start := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	pts := []Point{
		{Time: start, Temp: 30, Humidity: 35},
		{Time: start.Add(time.Hour), Temp: 31, Humidity: 18},
	}
	got := Evaluate(concelho(t, "evora"), pts, DefaultRules, start)
	if len(got) != 1 || got[0].Measure != Dry || got[0].Level != ipma.Red || got[0].Value != 18 {
		t.Errorf("got %+v", got)
	}
}

func TestDiff(t *testing.T) {
	a := Alert{Concelho: "beja", Measure: Heat, Day: "2026-07-10", Level: ipma.Yellow}
	if ev := Diff(State{}, []Alert{a}); len(ev) != 1 || ev[0].Kind != New {
		t.Errorf("new: %+v", ev)
	}
	if ev := Diff(State{Key(a): ipma.Yellow}, []Alert{a}); len(ev) != 0 {
		t.Errorf("same level: %+v", ev)
	}
	up := a
	up.Level = ipma.Red
	if ev := Diff(State{Key(a): ipma.Yellow}, []Alert{up}); len(ev) != 1 || ev[0].Kind != Escalated || ev[0].PrevLevel != ipma.Yellow {
		t.Errorf("escalated: %+v", ev)
	}
	if ev := Diff(State{Key(a): ipma.Red}, []Alert{a}); len(ev) != 0 {
		t.Errorf("downgrade must be silent: %+v", ev)
	}
}

func TestLocationsCoverEveryConcelho(t *testing.T) {
	for _, c := range ipma.Concelhos {
		if l, ok := LocationFor(c); !ok || l.ID == 0 {
			t.Errorf("%s (%s): no forecast location", c.Label, c.INE)
		}
	}
	if len(locationRows) != len(ipma.Concelhos) {
		t.Errorf("%d location rows for %d concelhos: stale entries?", len(locationRows), len(ipma.Concelhos))
	}
}

func TestHTTPClient_ConditionalRequests(t *testing.T) {
	sample, err := os.ReadFile("../../testdata/forecast_aggregate.json")
	if err != nil {
		t.Fatal(err)
	}
	var calls, notModified atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/public-data/forecast/aggregate/1110600.json" {
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(r.UserAgent(), "alertas/") {
			t.Errorf("User-Agent %q", r.UserAgent())
		}
		if r.Header.Get("If-None-Match") == `W/"v1"` {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `W/"v1"`)
		w.Write(sample)
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL)
	first, err := c.Forecast(context.Background(), 1110600)
	if err != nil || len(first) != 71 {
		t.Fatalf("first fetch: %d points, %v", len(first), err)
	}
	second, err := c.Forecast(context.Background(), 1110600)
	if err != nil || len(second) != 71 || notModified.Load() != 1 {
		t.Fatalf("second fetch should be a 304 reusing the points: %d points, %v, %d 304s", len(second), err, notModified.Load())
	}
	if _, err := c.Forecast(context.Background(), 999); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing location: %v", err)
	}
}

// fakeClient returns canned points per location, or an error.
type fakeClient struct {
	points func(id int) ([]Point, error)
	calls  int
}

func (f *fakeClient) Forecast(_ context.Context, id int) ([]Point, error) {
	f.calls++
	return f.points(id)
}

func newTestPoller(c Client, now time.Time) *Poller {
	p := NewPoller(c, DefaultRules, 3*time.Hour, 0)
	p.now = func() time.Time { return now }
	return p
}

func TestSweep(t *testing.T) {
	now := time.Date(2026, 7, 10, 10, 0, 0, 0, time.UTC)
	bejaLoc, _ := LocationFor(concelho(t, "beja"))
	hot := true
	fc := &fakeClient{points: func(id int) ([]Point, error) {
		if id == bejaLoc.ID {
			if !hot {
				return nil, errors.New("timeout")
			}
			return hours(now, 39, 41), nil
		}
		return hours(now, 25, 26), nil
	}}
	p := newTestPoller(fc, now)
	var updates int
	p.OnUpdate(func(Snapshot) { updates++ })

	if _, ok := p.SnapshotJSON(); ok {
		t.Fatal("snapshot before the first sweep")
	}
	if err := p.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fc.calls != len(locationIDs) || len(locationIDs) < 290 {
		t.Errorf("%d calls for %d locations", fc.calls, len(locationIDs))
	}
	snap, _ := p.Snapshot()
	if len(snap.Alerts) != 1 || snap.Alerts[0].Concelho != "beja" || snap.Alerts[0].Level != ipma.Red || updates != 1 {
		t.Fatalf("alerts: %+v (updates %d)", snap.Alerts, updates)
	}

	// A failing location keeps its last forecast.
	hot = false
	if err := p.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if snap, _ := p.Snapshot(); len(snap.Alerts) != 1 {
		t.Errorf("Beja's alert lost after one failed fetch: %+v", snap.Alerts)
	}
}

func TestSweep_AbortsWhenIPMAIsDown(t *testing.T) {
	fc := &fakeClient{points: func(int) ([]Point, error) { return nil, errors.New("connection refused") }}
	p := newTestPoller(fc, time.Now())
	err := p.Sweep(context.Background())
	if err == nil || fc.calls != maxFailuresInARow {
		t.Errorf("want an abort after %d calls, got %d calls, err %v", maxFailuresInARow, fc.calls, err)
	}
	if _, ok := p.Snapshot(); ok {
		t.Error("published a snapshot with no data")
	}
}

func TestMockProducesAlerts(t *testing.T) {
	base := time.Date(2026, 11, 6, 15, 30, 0, 0, time.UTC)
	m := &MockClient{Path: "../../testdata/forecast_aggregate.json", Base: base}
	p := newTestPoller(m, base)
	if err := p.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap, _ := p.Snapshot()
	seen := map[Measure]bool{}
	for _, a := range snap.Alerts {
		seen[a.Measure] = true
	}
	if !seen[Heat] || !seen[Cold] || !seen[Dry] {
		t.Errorf("mock should exercise every measure, got %v (%d alerts)", seen, len(snap.Alerts))
	}
	pts, _ := m.Forecast(context.Background(), 1110600)
	if !pts[0].Time.Equal(base.Truncate(time.Hour)) {
		t.Errorf("mock should start at Base's hour, starts %s", pts[0].Time)
	}
}
