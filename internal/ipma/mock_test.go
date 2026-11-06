package ipma_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

func TestMock_RelativeTimes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mock.json")
	err := os.WriteFile(path, []byte(`[
		{"idAreaAviso":"LSB","awarenessLevelID":"yellow","startTime":"now-1h","endTime":"now+90m"},
		{"idAreaAviso":"PTO","awarenessLevelID":"red","startTime":"now","endTime":"2030-01-01T00:00:00"}]`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 6, 12, 30, 45, 0, time.UTC)
	m := ipma.MockClient{Path: path, Base: now}

	ws, err := m.Warnings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 2 {
		t.Fatalf("want 2 warnings, got %d", len(ws))
	}
	base := now.Truncate(time.Minute)
	if !ws[0].Start.Equal(base.Add(-time.Hour)) || !ws[0].End.Equal(base.Add(90*time.Minute)) {
		t.Errorf("relative times wrong: %v → %v", ws[0].Start, ws[0].End)
	}
	if !ws[1].Start.Equal(base) {
		t.Errorf(`"now" resolved to %v, want %v`, ws[1].Start, base)
	}
	if ws[1].End.Year() != 2030 {
		t.Errorf("absolute time not kept: %v", ws[1].End)
	}
}

func TestMock_ReReadsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mock.json")
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := ipma.MockClient{Path: path}

	write(`[]`)
	if ws, _ := m.Warnings(context.Background()); len(ws) != 0 {
		t.Fatalf("want 0, got %d", len(ws))
	}
	write(`[{"idAreaAviso":"LSB","awarenessLevelID":"orange","startTime":"now","endTime":"now+1h"}]`)
	if ws, _ := m.Warnings(context.Background()); len(ws) != 1 {
		t.Fatalf("edit not picked up: want 1, got %d", len(ws))
	}
}

func TestMock_SampleFileIsValid(t *testing.T) {
	ws, err := ipma.MockClient{Path: "../../testdata/mock.json"}.Warnings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) < 5 {
		t.Errorf("sample mock file looks too small: %d warnings", len(ws))
	}
}
