package ipma_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

func serve(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-data/forecast/warnings/warnings_www.json" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if !strings.HasPrefix(r.UserAgent(), "alertas/") {
			t.Errorf("missing identifiable User-Agent, got %q", r.UserAgent())
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestWarnings_CapturedFeed(t *testing.T) {
	body, err := os.ReadFile("../../testdata/warnings_www.json")
	if err != nil {
		t.Fatal(err)
	}
	ts := serve(t, 200, string(body))

	ws, err := ipma.New(ts.URL).Warnings(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ws) == 0 {
		t.Fatal("captured feed decoded to zero warnings")
	}
	for _, w := range ws {
		if _, ok := ipma.AreaByID(w.AreaID); !ok {
			t.Errorf("captured feed has unknown area %q: add it to ipma.Areas", w.AreaID)
		}
		if w.Start.IsZero() || w.End.IsZero() {
			t.Errorf("zero time in %+v", w)
		}
	}
}

func TestWarnings_ParsesFields(t *testing.T) {
	// The Madeira row is dropped: the app covers mainland Portugal only.
	ts := serve(t, 200, `[{"text":" Rajadas até 130 km/h. ","awarenessTypeName":"Vento","idAreaAviso":"LSB",
		"startTime":"2026-11-07T18:00:00","awarenessLevelID":"Orange","endTime":"2026-11-08T00:00:00"},
		{"text":"Rajadas até 130 km/h.","awarenessTypeName":"Vento","idAreaAviso":"MRM",
		"startTime":"2026-11-07T18:00:00","awarenessLevelID":"Orange","endTime":"2026-11-08T00:00:00"}]`)

	ws, err := ipma.New(ts.URL).Warnings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 {
		t.Fatalf("want 1 warning, got %d", len(ws))
	}
	w := ws[0]
	want := ipma.Warning{
		AreaID: "LSB", AreaName: "Lisboa",
		Type: "Vento", Level: ipma.Orange, Text: "Rajadas até 130 km/h.",
		Start: time.Date(2026, 11, 7, 18, 0, 0, 0, ipma.FeedLocation),
		End:   time.Date(2026, 11, 8, 0, 0, 0, 0, ipma.FeedLocation),
	}
	if w != want {
		t.Errorf("got  %+v\nwant %+v", w, want)
	}
}

func TestWarnings_DropsAreasOutsideMainland(t *testing.T) {
	// Madeira (MCS, MPS), the Azores (AOR) and unknown codes are dropped.
	row := `{"idAreaAviso":%q,"awarenessLevelID":"yellow","startTime":"2026-11-07T18:00:00","endTime":"2026-11-08T00:00:00"}`
	var rows []string
	for _, id := range []string{"MCS", "AOR", "FAR", "MPS", "XYZ"} {
		rows = append(rows, fmt.Sprintf(row, id))
	}
	ts := serve(t, 200, "["+strings.Join(rows, ",")+"]")
	ws, err := ipma.New(ts.URL).Warnings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0].AreaID != "FAR" || ws[0].AreaName != "Faro" {
		t.Errorf("want only the Faro warning, got %+v", ws)
	}
}

func TestWarnings_SkipsBadTimes(t *testing.T) {
	ts := serve(t, 200, `[
		{"idAreaAviso":"LSB","awarenessLevelID":"yellow","startTime":"garbage","endTime":"2026-11-08T00:00:00"},
		{"idAreaAviso":"PTO","awarenessLevelID":"yellow","startTime":"2026-11-07T18:00:00","endTime":"2026-11-08T00:00:00"}]`)
	ws, err := ipma.New(ts.URL).Warnings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0].AreaID != "PTO" {
		t.Errorf("want only the PTO warning, got %+v", ws)
	}
}

func TestWarnings_EmptyAndNull(t *testing.T) {
	for _, body := range []string{`[]`, `null`} {
		ts := serve(t, 200, body)
		ws, err := ipma.New(ts.URL).Warnings(context.Background())
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", body, err)
		}
		if ws == nil || len(ws) != 0 {
			t.Errorf("%s: want empty non-nil slice, got %#v", body, ws)
		}
	}
}

func TestWarnings_Malformed(t *testing.T) {
	ts := serve(t, 200, `{not json`)
	if _, err := ipma.New(ts.URL).Warnings(context.Background()); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

func TestWarnings_OversizedBodyFails(t *testing.T) {
	// A valid feed padded past the cap: it must be cut off and rejected,
	// not read whole.
	ts := serve(t, 200, "["+strings.Repeat(" ", ipma.MaxResponseBytes)+"]")
	if _, err := ipma.New(ts.URL).Warnings(context.Background()); err == nil {
		t.Fatal("expected error for a body over MaxResponseBytes")
	}
}

func TestWarnings_Non200IncludesBody(t *testing.T) {
	ts := serve(t, 503, "maintenance")
	_, err := ipma.New(ts.URL).Warnings(context.Background())
	if err == nil || !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "maintenance") {
		t.Fatalf("want error with status and body, got %v", err)
	}
}

func TestLevelRank(t *testing.T) {
	if !(ipma.Red.Rank() > ipma.Orange.Rank() && ipma.Orange.Rank() > ipma.Yellow.Rank() && ipma.Yellow.Rank() > ipma.Green.Rank()) {
		t.Error("levels are not ranked red > orange > yellow > green")
	}
	if ipma.Level("purple").Rank() != 0 {
		t.Error("unknown level should rank as green")
	}
}

func TestAreas_UniqueAndComplete(t *testing.T) {
	if len(ipma.Areas) != 18 {
		t.Errorf("want 18 mainland warning areas, got %d", len(ipma.Areas))
	}
	if _, err := time.LoadLocation(ipma.TimeZone); err != nil {
		t.Errorf("bad timezone %q: %v", ipma.TimeZone, err)
	}
	seen := map[string]bool{}
	for _, a := range ipma.Areas {
		if seen[a.ID] {
			t.Errorf("duplicate area %q", a.ID)
		}
		seen[a.ID] = true
	}
}
