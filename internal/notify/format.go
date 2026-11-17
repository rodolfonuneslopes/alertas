// Package notify turns warning events into Telegram messages for the chats
// subscribed to the affected concelhos, and sends them.
package notify

import (
	"cmp"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the distroless image may lack a zoneinfo database

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

// maxMessageLen keeps messages under Telegram's 4096-character limit, with
// room to spare.
const maxMessageLen = 3800

var (
	levelEmoji = map[ipma.Level]string{ipma.Yellow: "🟡", ipma.Orange: "🟠", ipma.Red: "🔴"}
	levelName  = map[ipma.Level]string{ipma.Yellow: "amarelo", ipma.Orange: "laranja", ipma.Red: "vermelho"}
	weekdays   = [...]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
)

// LevelName is the Portuguese name of a level ("laranja").
func LevelName(l ipma.Level) string { return levelName[l] }

// MinLevelLabel describes a subscription threshold ("laranja ou superior").
func MinLevelLabel(l ipma.Level) string {
	if l == ipma.Red {
		return "só vermelho"
	}
	return levelName[l] + " ou superior"
}

// AreaPhrase names a warning area the way a message should: "distrito de
// Lisboa".
func AreaPhrase(areaID string) string {
	a, ok := ipma.AreaByID(areaID)
	if !ok {
		return areaID
	}
	return "distrito de " + a.Name
}

// AreasPhrase names all the areas a concelho is covered by.
func AreasPhrase(c ipma.Concelho) string {
	parts := make([]string, len(c.Areas))
	for i, a := range c.Areas {
		parts[i] = AreaPhrase(a)
	}
	return joinPT(parts)
}

// joinPT joins with commas and a final "e": "a, b e c".
func joinPT(parts []string) string {
	if len(parts) <= 1 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " e " + parts[len(parts)-1]
}

// formatWindow renders when a warning happens, relative to now, in
// Portuguese time, so the reader doesn't confuse it with the time Telegram
// shows for the message (≈ when it was issued):
//
//	🕒 Hoje, das 15:00 às 18:00
//	🕒 Amanhã (sáb 07), das 15:00 às 21:00
//	🕒 Hoje às 22:00 até amanhã às 06:00
//	🕒 Em vigor até às 18:00
func formatWindow(start, end, now time.Time) string {
	loc := lisbon()
	s, e, n := start.In(loc), end.In(loc), now.In(loc)
	var out string
	switch {
	case !s.After(n) && e.After(n): // already in force
		if sameDay(e, n) {
			out = "Em vigor até " + at(e)
		} else {
			out = "Em vigor até " + dayName(e, n) + " " + at(e)
		}
	case sameDay(s, e):
		out = startDay(s, n) + ", " + from(s) + " " + s.Format("15:04") + " " + at(e)
	default: // crosses midnight
		out = startDay(s, n) + " " + at(s) + " até " + dayName(e, n) + " " + at(e)
	}
	return "🕒 " + out
}

// lisbon is mainland Portugal's time zone (UTC if the database lacks it,
// which time/tzdata prevents).
func lisbon() *time.Location {
	if l, err := time.LoadLocation(ipma.TimeZone); err == nil {
		return l
	}
	return time.UTC
}

// dayName is "hoje", "amanhã" or "sáb 07".
func dayName(t, now time.Time) string {
	switch {
	case sameDay(t, now):
		return "hoje"
	case sameDay(t, now.AddDate(0, 0, 1)):
		return "amanhã"
	}
	return shortDay(t)
}

// startDay opens the line: "Hoje", "Amanhã (sáb 07)" (the date too, since
// "amanhã" is easy to misread late at night) or "Dom 08".
func startDay(t, now time.Time) string {
	if sameDay(t, now.AddDate(0, 0, 1)) {
		return "Amanhã (" + shortDay(t) + ")"
	}
	return capitalize(dayName(t, now))
}

func shortDay(t time.Time) string { return fmt.Sprintf("%s %02d", weekdays[t.Weekday()], t.Day()) }

func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

// at is "às 15:00", but "à 01:00": one o'clock is singular in Portuguese.
func at(t time.Time) string {
	if t.Hour() == 1 {
		return "à " + t.Format("15:04")
	}
	return "às " + t.Format("15:04")
}

// from is the matching "das 15:00" / "da 01:00", without the time.
func from(t time.Time) string {
	if t.Hour() == 1 {
		return "da"
	}
	return "das"
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// Matched is an event together with the chat's concelhos it affects.
type Matched struct {
	warnings.Event
	Concelhos []string // labels, in subscription order
	Ref       Ref      // what it is, to clean up its message once it ends
}

// Ref identifies what a message is about across polls: an IPMA warning
// (warnings.Key) or one of the site's alerts (forecast.Key).
type Ref struct{ Kind, Key string }

const (
	KindWarning = "warning"
	KindAlert   = "alert"
)

// Match assigns events to chats: a chat gets an event when one of its
// concelhos is in the event's area and the level meets that subscription's
// minimum. Several concelhos in the same area yield one entry listing all.
func Match(events []warnings.Event, subs []store.Subscription) map[int64][]Matched {
	out := map[int64][]Matched{}
	index := map[int64]map[string]int{} // chat → event key → position in out[chat]
	for _, sub := range subs {
		c, ok := ipma.ConcelhoByID(sub.Concelho)
		if !ok {
			continue // concelho removed from the table; ignore stale rows
		}
		for _, ev := range events {
			if !slices.Contains(c.Areas, ev.Warning.AreaID) || ev.Warning.Level.Rank() < sub.MinLevel.Rank() {
				continue
			}
			if index[sub.ChatID] == nil {
				index[sub.ChatID] = map[string]int{}
			}
			k := warnings.Key(ev.Warning)
			if i, seen := index[sub.ChatID][k]; seen {
				if !slices.Contains(out[sub.ChatID][i].Concelhos, c.Label) {
					out[sub.ChatID][i].Concelhos = append(out[sub.ChatID][i].Concelhos, c.Label)
				}
				continue
			}
			index[sub.ChatID][k] = len(out[sub.ChatID])
			out[sub.ChatID] = append(out[sub.ChatID], Matched{Event: ev, Concelhos: []string{c.Label}, Ref: Ref{KindWarning, k}})
		}
	}
	for _, ms := range out {
		sortMatched(ms)
	}
	return out
}

// Most severe first, then soonest, then by area.
func sortMatched(ms []Matched) {
	slices.SortStableFunc(ms, func(a, b Matched) int {
		return cmp.Or(
			b.Warning.Level.Rank()-a.Warning.Level.Rank(),
			a.Warning.Start.Compare(b.Warning.Start),
			cmp.Compare(a.Warning.AreaID, b.Warning.AreaID),
		)
	})
}

// FormatWarning renders one warning as an HTML block for Telegram; now
// makes its time line relative ("Hoje", "Amanhã", "Em vigor até").
func FormatWarning(m Matched, now time.Time) string {
	w := m.Warning
	var b strings.Builder
	emoji := levelEmoji[w.Level]
	if m.Kind == warnings.Escalated {
		fmt.Fprintf(&b, "%s <b>Agravado para %s · %s</b> (era %s)\n", emoji, levelName[w.Level], html.EscapeString(w.Type), levelName[m.PrevLevel])
	} else {
		fmt.Fprintf(&b, "%s <b>Aviso %s · %s</b>\n", emoji, levelName[w.Level], html.EscapeString(w.Type))
	}
	fmt.Fprintf(&b, "%s\n", html.EscapeString(placeLine(m)))
	b.WriteString(formatWindow(w.Start, w.End, now))
	if w.Text != "" {
		b.WriteString("\n" + html.EscapeString(w.Text))
	}
	return b.String()
}

// placeLine is "Distrito de Lisboa (Sintra e Cascais)".
func placeLine(m Matched) string {
	return capitalize(AreaPhrase(m.Warning.AreaID)) + " (" + joinPT(m.Concelhos) + ")"
}

// Message is one Telegram message and the warnings in it.
type Message struct {
	Text  string
	Items []Matched
}

// Render builds the messages for one chat: a header and the warning blocks,
// split so no message exceeds Telegram's limit. No link to the site (owner's
// decision, 2026-11-13).
func Render(header string, ms []Matched, now time.Time) []Message {
	if len(ms) == 0 {
		return nil
	}
	var out []Message
	var cur strings.Builder
	var items []Matched
	cur.WriteString(header)
	for _, m := range ms {
		block := FormatWarning(m, now)
		if len(items) > 0 && cur.Len()+len(block)+2 > maxMessageLen {
			out = append(out, Message{Text: cur.String(), Items: items})
			cur.Reset()
			items = nil
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(block)
		items = append(items, m)
	}
	return append(out, Message{Text: cur.String(), Items: items})
}

// SentItems is what to remember about a sent message's warnings: the label
// is what the message shrinks to if it ends up too old to delete.
func SentItems(ms []Matched) []store.SentItem {
	loc := lisbon()
	out := make([]store.SentItem, len(ms))
	for i, m := range ms {
		w := m.Warning
		label := fmt.Sprintf("Aviso %s · %s\n%s, %s", levelName[w.Level], w.Type, placeLine(m), shortDay(w.Start.In(loc)))
		out[i] = store.SentItem{Kind: m.Ref.Kind, Key: m.Ref.Key, Label: label, End: w.End}
	}
	return out
}

// FinishedText replaces a message Telegram no longer lets the bot delete
// (over 48 h old): one short entry per warning, saying it ended or that a
// newer message replaced it.
func FinishedText(items []store.SentItem, now time.Time) string {
	parts := make([]string, len(items))
	for i, it := range items {
		status := "✅ <b>Terminado</b>"
		if it.Replaced && it.End.After(now) {
			status = "🔁 <b>Atualizado</b> (ver mensagem mais recente)"
		}
		parts[i] = status + " · " + html.EscapeString(it.Label)
	}
	return strings.Join(parts, "\n\n")
}

// NotificationHeader is the first line of a notification with n warnings.
func NotificationHeader(n int) string {
	if n == 1 {
		return ""
	}
	// Not "do IPMA": the list can include the site's own alerts.
	return fmt.Sprintf("<b>%d novos avisos</b>", n)
}
