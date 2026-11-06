package notify

import (
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
)

// ExtraDisclaimer must accompany extra alerts wherever they appear: they
// are the site's own thresholds, not IPMA's.
const ExtraDisclaimer = "calculados por este site com a previsão do IPMA; não são avisos do IPMA"

// MatchAlerts assigns extra-alert events to chats: a chat gets an event
// for a concelho it follows when the level meets that subscription's
// minimum. subs should only hold chats that opted in.
func MatchAlerts(events []forecast.Event, subs []store.Subscription) map[int64][]forecast.Event {
	out := map[int64][]forecast.Event{}
	for _, sub := range subs {
		for _, ev := range events {
			if ev.Alert.Concelho == sub.Concelho && ev.Alert.Level.Rank() >= sub.MinLevel.Rank() {
				out[sub.ChatID] = append(out[sub.ChatID], ev)
			}
		}
	}
	for _, evs := range out {
		sortEvents(evs)
	}
	return out
}

func sortEvents(evs []forecast.Event) {
	slices.SortFunc(evs, func(a, b forecast.Event) int { return forecast.CompareAlerts(a.Alert, b.Alert) })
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

// ValuePhrase describes an alert's extreme value: "máx. 39,2 °C".
func ValuePhrase(r forecast.Rule, v float64) string {
	prefix := "máx."
	if r.Below {
		prefix = "mín."
	}
	return fmt.Sprintf("%s %s %s", prefix, FormatNumber(v), r.Unit)
}

// ThresholdsPhrase lists a rule's thresholds: "≥ 35 / 38 / 40 °C".
func ThresholdsPhrase(r forecast.Rule) string {
	op := "≥"
	if r.Below {
		op = "≤"
	}
	return fmt.Sprintf("%s %s / %s / %s %s", op, FormatNumber(r.Yellow), FormatNumber(r.Orange), FormatNumber(r.Red), r.Unit)
}

// FormatAlert renders one extra alert as an HTML block for Telegram.
func FormatAlert(ev forecast.Event, rules []forecast.Rule) string {
	a := ev.Alert
	r := RuleFor(rules, a.Measure)
	name := a.Concelho
	area := ""
	if c, ok := ipma.ConcelhoByID(a.Concelho); ok {
		name = c.Label
		area = c.Areas[0] // only its timezone is used
	}
	var b strings.Builder
	emoji := levelEmoji[a.Level]
	if ev.Kind == forecast.Escalated {
		fmt.Fprintf(&b, "%s <b>%s · agravado para %s</b> (era %s) — %s\n", emoji, html.EscapeString(r.Name), levelName[a.Level], levelName[ev.PrevLevel], html.EscapeString(name))
	} else {
		fmt.Fprintf(&b, "%s <b>%s · %s</b> — %s\n", emoji, html.EscapeString(r.Name), levelName[a.Level], html.EscapeString(name))
	}
	fmt.Fprintf(&b, "%s · %s", formatWindow(a.Start, a.End, area), html.EscapeString(ValuePhrase(r, a.Value)))
	return b.String()
}

// RenderAlerts builds one chat's extra-alert messages. The disclaimer is
// always in the header, so no message can be mistaken for an IPMA warning.
func RenderAlerts(title string, evs []forecast.Event, rules []forecast.Rule, publicURL string) []string {
	if len(evs) == 0 {
		return nil
	}
	header := fmt.Sprintf("🌡️ <b>%s</b>\n<i>%s</i>", html.EscapeString(title), ExtraDisclaimer)
	footer := ""
	if publicURL != "" {
		footer = fmt.Sprintf("\n\n<a href=\"%s/#extra\">Ver no site</a>", html.EscapeString(publicURL))
	}
	blocks := make([]string, len(evs))
	for i, ev := range evs {
		blocks[i] = FormatAlert(ev, rules)
	}
	return pack(header, blocks, footer)
}

// CurrentAlerts turns a snapshot's alerts for the given subscriptions
// into "new" events, for showing what's already forecast (/avisos).
func CurrentAlerts(alerts []forecast.Alert, subs []store.Subscription, chatID int64) []forecast.Event {
	events := make([]forecast.Event, len(alerts))
	for i, a := range alerts {
		events[i] = forecast.Event{Kind: forecast.New, Alert: a}
	}
	return MatchAlerts(events, subs)[chatID]
}

// LevelEmoji is the coloured circle for a level.
func LevelEmoji(l ipma.Level) string { return levelEmoji[l] }
