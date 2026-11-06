package warnings

import (
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// EventKind says why a warning is worth notifying.
type EventKind int

const (
	New       EventKind = iota // first time we see this warning
	Escalated                  // seen before at a lower level
)

// Event is a warning subscribers should hear about.
type Event struct {
	Kind      EventKind
	Warning   ipma.Warning
	PrevLevel ipma.Level // for Escalated: the level previously notified
}

// State is what has already been seen (and notified), by Key.
type State map[string]ipma.Level

// Key identifies a warning across polls: same area, type and start time.
// IPMA may revise the level or text of a warning window; it stays the same
// warning. A new start time is a new warning.
func Key(w ipma.Warning) string {
	return w.AreaID + "|" + w.Type + "|" + w.Start.UTC().Format(time.RFC3339)
}

// Diff compares the current warnings with what has been seen before.
//
//   - a key not in prev → New
//   - a key in prev at a lower level → Escalated
//   - same or lower level, or only the text changed → nothing
//
// current should already be filtered by Relevant (no green, nothing ended).
// If the feed repeats a key, the highest level wins.
func Diff(prev State, current []ipma.Warning) []Event {
	best := map[string]ipma.Warning{}
	var order []string
	for _, w := range current {
		k := Key(w)
		cur, seen := best[k]
		if !seen {
			order = append(order, k)
		}
		if !seen || w.Level.Rank() > cur.Level.Rank() {
			best[k] = w
		}
	}

	var events []Event
	for _, k := range order {
		w := best[k]
		old, seen := prev[k]
		switch {
		case !seen:
			events = append(events, Event{Kind: New, Warning: w})
		case w.Level.Rank() > old.Rank():
			events = append(events, Event{Kind: Escalated, Warning: w, PrevLevel: old})
		}
	}
	return events
}
