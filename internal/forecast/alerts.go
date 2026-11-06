package forecast

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
)

// Point is one hourly forecast value. NaN marks a missing value.
type Point struct {
	Time     time.Time // start of the hour
	Temp     float64   // °C
	Humidity float64   // %
}

func (p Point) value(m Measure) float64 {
	if m == Dry {
		return p.Humidity
	}
	return p.Temp
}

// Alert is one concelho reaching a rule's level on one (local) day.
type Alert struct {
	Concelho string     `json:"concelho"` // ipma.Concelho.ID
	Measure  Measure    `json:"measure"`
	Level    ipma.Level `json:"level"`
	Day      string     `json:"day"`   // local date, YYYY-MM-DD
	Start    time.Time  `json:"start"` // first hour at yellow or above
	End      time.Time  `json:"end"`   // end of the last such hour
	Value    float64    `json:"value"` // the most extreme value that day
	// Expires is the end of Day: the alert's identity lives until then, so
	// a forecast that wobbles across a threshold isn't notified twice.
	Expires time.Time `json:"-"`
}

// Key identifies an alert for notification purposes: one per concelho,
// measure and day, whatever its level or hours.
func Key(a Alert) string { return a.Concelho + "|" + string(a.Measure) + "|" + a.Day }

// Evaluate turns one concelho's hourly forecast into alerts: for each rule
// and local day, the highest level reached in hours that haven't ended yet.
func Evaluate(c ipma.Concelho, points []Point, rules []Rule, now time.Time) []Alert {
	loc := concelhoLocation(c)
	var out []Alert
	for _, r := range rules {
		byDay := map[string]*Alert{}
		for _, p := range points {
			end := p.Time.Add(time.Hour)
			v := p.value(r.Measure)
			if !end.After(now) || v != v { // past hour, or NaN
				continue
			}
			lvl := r.Level(v)
			if lvl.Rank() == 0 {
				continue
			}
			local := p.Time.In(loc)
			day := local.Format(time.DateOnly)
			a, ok := byDay[day]
			if !ok {
				y, m, d := local.Date()
				a = &Alert{
					Concelho: c.ID, Measure: r.Measure, Level: lvl, Day: day,
					Start: p.Time, End: end, Value: v,
					Expires: time.Date(y, m, d+1, 0, 0, 0, 0, loc),
				}
				byDay[day] = a
				continue
			}
			if lvl.Rank() > a.Level.Rank() {
				a.Level = lvl
			}
			if r.worse(v, a.Value) {
				a.Value = v
			}
			if p.Time.Before(a.Start) {
				a.Start = p.Time
			}
			if end.After(a.End) {
				a.End = end
			}
		}
		for _, a := range byDay {
			a.Value = math.Round(a.Value*10) / 10 // IPMA gives one decimal
			out = append(out, *a)
		}
	}
	SortAlerts(out)
	return out
}

// SortAlerts orders alerts most severe first, then by day, measure and
// concelho, so output is stable.
func SortAlerts(as []Alert) { slices.SortFunc(as, CompareAlerts) }

// CompareAlerts is SortAlerts' order.
func CompareAlerts(a, b Alert) int {
	return cmp.Or(
		b.Level.Rank()-a.Level.Rank(),
		cmp.Compare(a.Day, b.Day),
		cmp.Compare(a.Measure, b.Measure),
		cmp.Compare(a.Concelho, b.Concelho),
	)
}

// concelhoLocation is the timezone days are counted in: the Azores are an
// hour behind the mainland and Madeira.
func concelhoLocation(c ipma.Concelho) *time.Location {
	name := "Europe/Lisbon"
	switch c.Region {
	case ipma.Acores:
		name = "Atlantic/Azores"
	case ipma.Madeira:
		name = "Atlantic/Madeira"
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

// State is the alerts already notified: key → level.
type State map[string]ipma.Level

// EventKind says why an alert is notified.
type EventKind int

const (
	New       EventKind = iota // first time this concelho/measure/day reaches a level
	Escalated                  // same key, higher level than notified before
)

// Event is an alert to notify.
type Event struct {
	Kind      EventKind
	Alert     Alert
	PrevLevel ipma.Level // for Escalated
}

// Diff compares current alerts with what was already notified. Lower or
// equal levels produce nothing: forecasts wobble, and a message for every
// wobble would be noise.
func Diff(prev State, current []Alert) []Event {
	var out []Event
	for _, a := range current {
		before, seen := prev[Key(a)]
		switch {
		case !seen:
			out = append(out, Event{Kind: New, Alert: a})
		case a.Level.Rank() > before.Rank():
			out = append(out, Event{Kind: Escalated, Alert: a, PrevLevel: before})
		}
	}
	return out
}
