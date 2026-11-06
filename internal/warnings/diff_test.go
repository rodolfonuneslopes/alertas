package warnings

import (
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

func TestDiff(t *testing.T) {
	lsbYellow := w("LSB", ipma.Yellow, 0, time.Hour)
	lsbOrange := w("LSB", ipma.Orange, 0, time.Hour)
	ptoRed := w("PTO", ipma.Red, 0, time.Hour)

	cases := []struct {
		name    string
		prev    State
		current []ipma.Warning
		want    []EventKind
	}{
		{"nothing before, nothing now", State{}, nil, nil},
		{"new warning", State{}, []ipma.Warning{lsbYellow}, []EventKind{New}},
		{"unchanged", State{Key(lsbYellow): ipma.Yellow}, []ipma.Warning{lsbYellow}, nil},
		{"escalated", State{Key(lsbYellow): ipma.Yellow}, []ipma.Warning{lsbOrange}, []EventKind{Escalated}},
		{"downgraded is silent", State{Key(lsbOrange): ipma.Orange}, []ipma.Warning{lsbYellow}, nil},
		{"one new among known", State{Key(lsbYellow): ipma.Yellow}, []ipma.Warning{lsbYellow, ptoRed}, []EventKind{New}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Diff(tc.prev, tc.current)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d events %+v, want %v", len(got), got, tc.want)
			}
			for i := range got {
				if got[i].Kind != tc.want[i] {
					t.Errorf("event %d: kind %v, want %v", i, got[i].Kind, tc.want[i])
				}
			}
		})
	}
}

func TestDiff_EscalationCarriesPreviousLevel(t *testing.T) {
	ev := Diff(State{Key(w("LSB", ipma.Yellow, 0, time.Hour)): ipma.Yellow}, []ipma.Warning{w("LSB", ipma.Red, 0, time.Hour)})
	if len(ev) != 1 || ev[0].PrevLevel != ipma.Yellow || ev[0].Warning.Level != ipma.Red {
		t.Errorf("got %+v", ev)
	}
}

func TestDiff_TextChangeIsSilent(t *testing.T) {
	a := w("LSB", ipma.Yellow, 0, time.Hour)
	b := a
	b.Text = "Texto revisto pelo IPMA."
	b.End = a.End.Add(3 * time.Hour) // IPMA extended it: still the same warning
	if ev := Diff(State{Key(a): ipma.Yellow}, []ipma.Warning{b}); len(ev) != 0 {
		t.Errorf("want no events, got %+v", ev)
	}
}

func TestDiff_NewStartTimeIsNewWarning(t *testing.T) {
	a := w("LSB", ipma.Yellow, 0, time.Hour)
	b := w("LSB", ipma.Yellow, 6*time.Hour, 9*time.Hour)
	if ev := Diff(State{Key(a): ipma.Yellow}, []ipma.Warning{a, b}); len(ev) != 1 || ev[0].Warning.Start != b.Start {
		t.Errorf("got %+v", ev)
	}
}

func TestDiff_DuplicateKeysKeepHighestLevel(t *testing.T) {
	ev := Diff(State{}, []ipma.Warning{w("LSB", ipma.Yellow, 0, time.Hour), w("LSB", ipma.Orange, 0, time.Hour)})
	if len(ev) != 1 || ev[0].Warning.Level != ipma.Orange {
		t.Errorf("got %+v", ev)
	}
}

func TestKey_IgnoresTimezoneRepresentation(t *testing.T) {
	a := w("LSB", ipma.Yellow, 0, time.Hour)
	b := a
	b.Start = a.Start.In(time.FixedZone("x", 3600))
	if Key(a) != Key(b) {
		t.Errorf("same instant, different keys: %q vs %q", Key(a), Key(b))
	}
}
