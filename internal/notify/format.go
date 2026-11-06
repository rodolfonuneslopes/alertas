// Package notify turns warning events into Telegram messages for the chats
// subscribed to the affected concelhos, and sends them.
package notify

import (
	"cmp"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the distroless image may lack a zoneinfo database

	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

// maxMessageLen keeps messages under Telegram's 4096-character limit, with
// room for the header and footer.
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
// Lisboa" on the mainland, the zone's own name elsewhere.
func AreaPhrase(areaID string) string {
	a, ok := ipma.AreaByID(areaID)
	if !ok {
		return areaID
	}
	if a.Region == ipma.Continente {
		return "distrito de " + a.Name
	}
	return a.Name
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

// formatWindow renders a time window in the area's timezone, matching the
// website: "sex 06, 15:00–18:00" or "sex 06, 15:00 → sáb 07, 00:00".
func formatWindow(start, end time.Time, areaID string) string {
	loc := time.UTC
	a, ok := ipma.AreaByID(areaID)
	if ok {
		if l, err := time.LoadLocation(a.TimeZone); err == nil {
			loc = l
		}
	}
	s, e := start.In(loc), end.In(loc)
	day := func(t time.Time) string { return fmt.Sprintf("%s %02d", weekdays[t.Weekday()], t.Day()) }
	out := fmt.Sprintf("%s, %s → %s, %s", day(s), s.Format("15:04"), day(e), e.Format("15:04"))
	if day(s) == day(e) && s.YearDay() == e.YearDay() {
		out = fmt.Sprintf("%s, %s–%s", day(s), s.Format("15:04"), e.Format("15:04"))
	}
	if ok && a.Region == ipma.Acores {
		out += " (hora dos Açores)"
	}
	return out
}

// Matched is an event together with the chat's concelhos it affects.
type Matched struct {
	warnings.Event
	Concelhos []string // labels, in subscription order
}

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
			out[sub.ChatID] = append(out[sub.ChatID], Matched{Event: ev, Concelhos: []string{c.Label}})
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

// FormatWarning renders one warning as an HTML block for Telegram.
func FormatWarning(m Matched) string {
	w := m.Warning
	var b strings.Builder
	emoji := levelEmoji[w.Level]
	if m.Kind == warnings.Escalated {
		fmt.Fprintf(&b, "%s <b>Agravado para %s · %s</b> (era %s)\n", emoji, levelName[w.Level], html.EscapeString(w.Type), levelName[m.PrevLevel])
	} else {
		fmt.Fprintf(&b, "%s <b>Aviso %s · %s</b>\n", emoji, levelName[w.Level], html.EscapeString(w.Type))
	}
	area := AreaPhrase(w.AreaID)
	area = strings.ToUpper(area[:1]) + area[1:]
	fmt.Fprintf(&b, "%s (%s)\n", html.EscapeString(area), html.EscapeString(joinPT(m.Concelhos)))
	b.WriteString(formatWindow(w.Start, w.End, w.AreaID))
	if w.Text != "" {
		b.WriteString("\n" + html.EscapeString(w.Text))
	}
	return b.String()
}

// Render builds the messages for one chat: a header, the warning blocks,
// and a link to the site, split so no message exceeds Telegram's limit.
func Render(header string, ms []Matched, publicURL string) []string {
	if len(ms) == 0 {
		return nil
	}
	footer := ""
	if publicURL != "" {
		link := publicURL
		areas := map[string]bool{}
		for _, m := range ms {
			areas[m.Warning.AreaID] = true
		}
		if len(areas) == 1 {
			link += "/?area=" + url.QueryEscape(ms[0].Warning.AreaID)
		}
		footer = fmt.Sprintf("\n\n<a href=\"%s\">Ver no mapa</a>", html.EscapeString(link))
	}
	blocks := make([]string, len(ms))
	for i, m := range ms {
		blocks[i] = FormatWarning(m)
	}
	return pack(header, blocks, footer)
}

// pack joins blocks into as few messages as fit Telegram's limit: the
// header opens the first message and the footer closes the last.
func pack(header string, blocks []string, footer string) []string {
	var msgs []string
	var cur strings.Builder
	cur.WriteString(header)
	for _, block := range blocks {
		if cur.Len() > 0 && cur.Len()+len(block)+2 > maxMessageLen {
			msgs = append(msgs, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(block)
	}
	cur.WriteString(footer)
	return append(msgs, cur.String())
}

// NotificationHeader is the first line of a notification with n warnings.
func NotificationHeader(n int) string {
	if n == 1 {
		return ""
	}
	return fmt.Sprintf("<b>%d novos avisos do IPMA</b>", n)
}
