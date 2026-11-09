package forecast

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
		{Dry, 40.1, ipma.Green}, {Dry, 40, ipma.Yellow}, {Dry, 30.1, ipma.Yellow}, {Dry, 30, ipma.Orange},
		{Dry, 20.1, ipma.Orange}, {Dry, 20, ipma.Red}, {Dry, 5, ipma.Red},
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
	rules, err := LoadRules(write(`[{"measure":"humidade","name":"Humidade baixa","unit":"%","below":true,"yellow":35,"orange":25,"red":15}]`))
	if err != nil || len(rules) != 1 || rules[0].Yellow != 35 || !rules[0].Below {
		t.Fatalf("valid file: %+v, %v", rules, err)
	}
	bad := map[string]string{
		"wrong order":     `[{"measure":"humidade","name":"Humidade baixa","below":true,"yellow":20,"orange":30,"red":40}]`,
		"unknown measure": `[{"measure":"vento","name":"Vento","yellow":1,"orange":2,"red":3}]`,
		"heat is gone":    `[{"measure":"calor","name":"Calor","yellow":35,"orange":38,"red":40}]`,
		"cold is gone":    `[{"measure":"frio","name":"Frio","below":true,"yellow":7,"orange":4,"red":0}]`,
		"duplicate":       `[{"measure":"humidade","name":"A","below":true,"yellow":3,"orange":2,"red":1},{"measure":"humidade","name":"B","below":true,"yellow":3,"orange":2,"red":1}]`,
		"empty":           `[]`,
		"not json":        `humidade: 40`,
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
	if !first.Time.Equal(time.Date(2026, 11, 6, 2, 0, 0, 0, time.UTC)) || first.Humidity != 81.5 {
		t.Errorf("first point: %+v", first)
	}
}

func TestDecodeLenient(t *testing.T) {
	pts, err := Decode(strings.NewReader(`[
		{"idPeriodo":1,"dataPrev":"2026-11-06T10:00:00","tMed":"12.5","hR":45},
		{"idPeriodo":1,"dataPrev":"2026-11-06T11:00:00","hR":"-99.0"},
		{"idPeriodo":1,"dataPrev":"garbage","hR":"1"},
		{"idPeriodo":1,"dataPrev":"2026-11-06T12:00:00"},
		{"idPeriodo":24,"dataPrev":"2026-11-06T00:00:00","tMin":"3"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 3 || pts[0].Humidity != 45 {
		t.Fatalf("got %+v", pts)
	}
	if !math.IsNaN(pts[1].Humidity) || !math.IsNaN(pts[2].Humidity) {
		t.Errorf("-99 and missing should be NaN: %+v", pts[1:])
	}
	if _, err := Decode(strings.NewReader(`[{"idPeriodo":24,"dataPrev":"2026-11-06T00:00:00"}]`)); err == nil {
		t.Error("a file without hourly rows should be an error (format changed?)")
	}
	if _, err := Decode(strings.NewReader(`{"error":"x"}`)); err == nil {
		t.Error("non-array should be an error")
	}
}

// hours builds hourly points from start with the given humidities.
func hours(start time.Time, humidities ...float64) []Point {
	out := make([]Point, len(humidities))
	for i, v := range humidities {
		out[i] = Point{Time: start.Add(time.Duration(i) * time.Hour), Humidity: v}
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
	pts := hours(day, 45, 38, 25.4, 33, 41, math.NaN())
	now := day.Add(-time.Hour)

	got := Evaluate(beja, pts, DefaultRules, now)
	if len(got) != 1 {
		t.Fatalf("want one low-humidity alert, got %+v", got)
	}
	a := got[0]
	if a.Measure != Dry || a.Level != ipma.Orange || a.Value != 25.4 || a.Day != "2026-07-10" || a.Concelho != "beja" {
		t.Errorf("alert: %+v", a)
	}
	if !a.Start.Equal(day.Add(time.Hour)) || !a.End.Equal(day.Add(4*time.Hour)) {
		t.Errorf("window %s–%s, want the 38..33 hours", a.Start, a.End)
	}
	if want := time.Date(2026, 7, 10, 23, 0, 0, 0, time.UTC); !a.Expires.Equal(want) {
		t.Errorf("expires %s, want local midnight %s", a.Expires, want)
	}

	// Hours that have ended don't count: by 13:00 UTC the 25.4 hour is over.
	later := Evaluate(beja, pts, DefaultRules, day.Add(3*time.Hour))
	if len(later) != 1 || later[0].Level != ipma.Yellow || later[0].Value != 33 {
		t.Errorf("after the peak: %+v", later)
	}
}

func TestEvaluate_DaysAreLocal(t *testing.T) {
	// 22:00–00:00 UTC in summer is 23:00–01:00 in Lisbon (UTC+1): the
	// second hour belongs to the next local day, so there are two alerts.
	start := time.Date(2026, 7, 10, 22, 0, 0, 0, time.UTC)
	pts := hours(start, 15, 15)
	now := start.Add(-time.Hour)
	got := Evaluate(concelho(t, "lisboa"), pts, DefaultRules, now)
	if len(got) != 2 || got[0].Day != "2026-07-10" || got[1].Day != "2026-07-11" {
		t.Errorf("Lisbon summer: want 10 and 11 July, got %+v", got)
	}
}

func TestEvaluate_Humidity(t *testing.T) {
	start := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	pts := []Point{
		{Time: start, Humidity: 35},
		{Time: start.Add(time.Hour), Humidity: 18},
	}
	got := Evaluate(concelho(t, "evora"), pts, DefaultRules, start)
	if len(got) != 1 || got[0].Measure != Dry || got[0].Level != ipma.Red || got[0].Value != 18 {
		t.Errorf("got %+v", got)
	}
}

func TestDiff(t *testing.T) {
	a := Alert{Concelho: "beja", Measure: Dry, Day: "2026-07-10", Level: ipma.Yellow}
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
	up := true
	fc := &fakeClient{points: func(id int) ([]Point, error) {
		if id == bejaLoc.ID {
			if !up {
				return nil, errors.New("timeout")
			}
			return hours(now, 18, 15), nil
		}
		return hours(now, 80, 85), nil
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
	if fc.calls != len(locationIDs) || len(locationIDs) != 278 { // one per mainland concelho
		t.Errorf("%d calls for %d locations", fc.calls, len(locationIDs))
	}
	snap, _ := p.Snapshot()
	if len(snap.Alerts) != 1 || snap.Alerts[0].Concelho != "beja" || snap.Alerts[0].Level != ipma.Red || updates != 1 {
		t.Fatalf("alerts: %+v (updates %d)", snap.Alerts, updates)
	}

	// A failing location keeps its last forecast.
	up = false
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
	// Low humidity at every level, only in the districts the mock dries.
	levels := map[ipma.Level]bool{}
	for _, a := range snap.Alerts {
		levels[a.Level] = true
		c, _ := ipma.ConcelhoByID(a.Concelho)
		if a.Measure != Dry || !slices.Contains([]string{"Beja", "Évora", "Faro", "Setúbal", "Santarém"}, c.District) {
			t.Errorf("unexpected mock alert %+v (%s)", a, c.District)
		}
	}
	if !levels[ipma.Yellow] || !levels[ipma.Orange] || !levels[ipma.Red] {
		t.Errorf("mock should reach every level, got %v (%d alerts)", levels, len(snap.Alerts))
	}
	pts, _ := m.Forecast(context.Background(), 1110600)
	if !pts[0].Time.Equal(base.Truncate(time.Hour)) {
		t.Errorf("mock should start at Base's hour, starts %s", pts[0].Time)
	}
}
