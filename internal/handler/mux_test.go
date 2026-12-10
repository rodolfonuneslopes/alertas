package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/rodolfonuneslopes/alertas/internal/handler"
)

type fakeSource struct {
	b  []byte
	ok bool
}

func (f fakeSource) SnapshotJSON() ([]byte, bool) { return f.b, f.ok }

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestWarnings_BeforeFirstPoll(t *testing.T) {
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/api/warnings")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("missing Retry-After")
	}
}

func TestWarnings_ServesSnapshot(t *testing.T) {
	body := `{"fetchedAt":"2026-11-06T12:00:00Z","warnings":[]}`
	rec := get(t, handler.NewMux(fakeSource{b: []byte(body), ok: true}, handler.Config{}), "/api/warnings")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if rec.Body.String() != body {
		t.Errorf("body = %s", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=60" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

func TestAreas(t *testing.T) {
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/api/areas")
	var areas []struct{ ID, Name string }
	if err := json.Unmarshal(rec.Body.Bytes(), &areas); err != nil {
		t.Fatal(err)
	}
	if len(areas) != 18 || areas[0].ID == "" || areas[0].Name == "" {
		t.Errorf("unexpected areas payload: %+v", areas)
	}
}

func TestHealthz(t *testing.T) {
	// Healthy even before the first poll: an IPMA outage must not make
	// Kubernetes restart a pod that is serving fine.
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/")
	for _, h := range []string{"Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Strict-Transport-Security"} {
		if rec.Header().Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
}

func TestStatic_IndexRevalidatesAssetsImmutable(t *testing.T) {
	mux := handler.NewMux(fakeSource{}, handler.Config{})

	idx := get(t, mux, "/")
	if idx.Code != http.StatusOK || !strings.Contains(idx.Body.String(), "app.js") {
		t.Fatalf("index not served: %d", idx.Code)
	}
	if cc := idx.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("index Cache-Control = %q, want no-cache", cc)
	}

	js := get(t, mux, "/app.js")
	if cc := js.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("asset Cache-Control = %q, want immutable", cc)
	}
}

// Every local file index.html links to (scripts, styles, the icon) must be
// served: a missing one fails silently in the browser, as a 404.
func TestStatic_IndexReferencesExist(t *testing.T) {
	mux := handler.NewMux(fakeSource{}, handler.Config{})
	body := get(t, mux, "/").Body.String()

	refs := regexp.MustCompile(`(?:src|href)="([^"#:]+)"`).FindAllStringSubmatch(body, -1)
	if len(refs) < 4 {
		t.Fatalf("found only %d local references in index.html", len(refs))
	}
	for _, m := range refs {
		path := "/" + strings.SplitN(m[1], "?", 2)[0]
		if rec := get(t, mux, path); rec.Code != http.StatusOK {
			t.Errorf("index.html references %s, served %d", path, rec.Code)
		}
	}
	if !strings.Contains(body, `rel="icon"`) {
		t.Error(`index.html has no rel="icon": browsers then request /favicon.ico and get a 404`)
	}
}

func TestConcelhos(t *testing.T) {
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/api/concelhos")
	var cs []struct {
		ID, Label string
		Areas     []string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cs); err != nil {
		t.Fatal(err)
	}
	if len(cs) != 278 || cs[0].ID == "" || len(cs[0].Areas) == 0 {
		t.Errorf("unexpected concelhos payload: %d entries, first %+v", len(cs), cs[0])
	}
}

func TestConfig(t *testing.T) {
	var cfg struct{ TelegramBot string }
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/api/config")
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if cfg.TelegramBot != "" {
		t.Errorf("no bot configured, got %q", cfg.TelegramBot)
	}
	rec = get(t, handler.NewMux(fakeSource{}, handler.Config{TelegramBot: func() string { return "AlertasBot" }}), "/api/config")
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if cfg.TelegramBot != "AlertasBot" {
		t.Errorf("got %q", cfg.TelegramBot)
	}
}

func TestAlerts(t *testing.T) {
	if rec := get(t, handler.NewMux(fakeSource{}, handler.Config{}), "/api/alerts"); rec.Code != http.StatusNotFound {
		t.Errorf("turned off: got %d, want 404", rec.Code)
	}
	if rec := get(t, handler.NewMux(fakeSource{}, handler.Config{Alerts: fakeSource{}}), "/api/alerts"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("before the first sweep: got %d, want 503", rec.Code)
	}
	body := `{"fetchedAt":"2026-11-06T12:00:00Z","rules":[],"alerts":[]}`
	rec := get(t, handler.NewMux(fakeSource{}, handler.Config{Alerts: fakeSource{b: []byte(body), ok: true}}), "/api/alerts")
	if rec.Code != http.StatusOK || rec.Body.String() != body || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}
