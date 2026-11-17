package notify

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

// The site's own alerts (low humidity) reach Telegram exactly like IPMA's
// warnings, to every subscriber: each becomes a warning-shaped Matched, so
// the minimum level, formatting, headers and clean-up are shared. Texts that
// cover both never call them IPMA's.

// alertWarning gives an alert the warning shape: its concelho's district as
// the area, the rule's name as the type, and the concelho's extreme value
// as the text (the same wording as the site's cards).
func alertWarning(a forecast.Alert, r forecast.Rule, c ipma.Concelho) ipma.Warning {
	areaID := c.Areas[0]
	areaName := areaID
	if area, ok := ipma.AreaByID(areaID); ok {
		areaName = area.Name
	}
	values := "Valores máximos"
	if r.Below {
		values = "Valores mínimos"
	}
	return ipma.Warning{
		AreaID: areaID, AreaName: areaName, Type: r.Name, Level: a.Level, Start: a.Start, End: a.End,
		Text: fmt.Sprintf("%s previstos: %s %s %s.", values, c.Label, FormatNumber(a.Value), r.Unit),
	}
}

// MatchAlerts assigns alert events to chats. Unlike IPMA's district-wide
// warnings, an alert is for one concelho, so a chat gets it only for a
// concelho it follows, when the level meets that subscription's minimum.
func MatchAlerts(events []forecast.Event, rules []forecast.Rule, subs []store.Subscription) map[int64][]Matched {
	out := map[int64][]Matched{}
	for _, sub := range subs {
		c, ok := ipma.ConcelhoByID(sub.Concelho)
		if !ok || len(c.Areas) == 0 {
			continue // concelho removed from the table; ignore stale rows
		}
		for _, ev := range events {
			if ev.Alert.Concelho != sub.Concelho || ev.Alert.Level.Rank() < sub.MinLevel.Rank() {
				continue
			}
			kind := warnings.New
			if ev.Kind == forecast.Escalated {
				kind = warnings.Escalated
			}
			w := alertWarning(ev.Alert, RuleFor(rules, ev.Alert.Measure), c)
			out[sub.ChatID] = append(out[sub.ChatID], Matched{
				Event:     warnings.Event{Kind: kind, Warning: w, PrevLevel: ev.PrevLevel},
				Concelhos: []string{c.Label},
				Ref:       Ref{KindAlert, forecast.Key(ev.Alert)},
			})
		}
	}
	for _, ms := range out {
		sortMatched(ms)
	}
	return out
}

// Current is what a chat sees when it subscribes and in /avisos: IPMA's
// warnings and the site's alerts for its subscriptions that haven't ended,
// in force or starting later (IPMA issues them up to ~3 days ahead),
// together, most severe first. Each one's time line says which.
//
// Upcoming ones matter most to a new subscriber: they were notified before
// the subscription existed, and starting isn't notified, so this is the
// only place they would see them.
func Current(ws []ipma.Warning, alerts []forecast.Alert, rules []forecast.Rule, subs []store.Subscription, chatID int64, now time.Time) []Matched {
	relevant := func(end time.Time) bool { return end.After(now) }
	var wevs []warnings.Event
	for _, w := range ws {
		if relevant(w.End) {
			wevs = append(wevs, warnings.Event{Kind: warnings.New, Warning: w})
		}
	}
	var aevs []forecast.Event
	for _, a := range alerts {
		if relevant(a.End) {
			aevs = append(aevs, forecast.Event{Kind: forecast.New, Alert: a})
		}
	}
	ms := append(Match(wevs, subs)[chatID], MatchAlerts(aevs, rules, subs)[chatID]...)
	sortMatched(ms)
	return ms
}

// RuleFor finds the rule for a measure (for names and units).
func RuleFor(rules []forecast.Rule, m forecast.Measure) forecast.Rule {
	for _, r := range rules {
		if r.Measure == m {
			return r
		}
	}
	return forecast.Rule{Measure: m, Name: string(m)}
}

// FormatNumber writes a value the Portuguese way: "38,5", "40".
func FormatNumber(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', -1, 64), ".", ",", 1)
}
