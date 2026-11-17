// Package bot is the Telegram bot: people subscribe to concelhos, choose a
// minimum level, list or remove subscriptions, and see current warnings.
// Notifications themselves are sent by package notify.
package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/notify"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/telegram"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

// API is the part of the Telegram client the bot uses.
type API interface {
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]telegram.Update, error)
	SendMessage(ctx context.Context, chatID int64, html string, markup *telegram.InlineKeyboardMarkup) (int, error)
	EditMessageText(ctx context.Context, chatID int64, messageID int, html string, markup *telegram.InlineKeyboardMarkup) error
	AnswerCallbackQuery(ctx context.Context, id, text string) error
}

// Snapshots gives the bot the current warnings (for /avisos).
type Snapshots interface {
	Snapshot() (warnings.Snapshot, bool)
}

// AlertSnapshots gives the bot the site's own current alerts (low humidity),
// shown together with IPMA's warnings.
type AlertSnapshots interface {
	Snapshot() (forecast.Snapshot, bool)
}

// Bot handles Telegram updates.
type Bot struct {
	api    API
	store  *store.Store
	snaps  Snapshots
	alerts AlertSnapshots // nil when the site's alerts are turned off (FORECAST_INTERVAL=off)
}

// New returns a Bot; call Run to start receiving updates. alerts may be
// nil: then only IPMA's warnings are shown.
func New(api API, st *store.Store, snaps Snapshots, alerts AlertSnapshots) *Bot {
	return &Bot{api: api, store: st, snaps: snaps, alerts: alerts}
}

// Commands is the "/" menu published to Telegram, in display order.
var (
	CommandOrder = []string{"subscrever", "listar", "avisos", "parar", "ajuda"}
	Commands     = map[string]string{
		"subscrever": "Escolher um concelho",
		"listar":     "Ver e remover os seus concelhos",
		"avisos":     "Avisos em vigor e previstos para os seus concelhos",
		"parar":      "Deixar de receber e apagar os seus dados",
		"ajuda":      "Como funciona",
	}
)

const (
	pollTimeout = 50 * time.Second
	offsetKey   = "telegram_offset"
	// maxSearchButtons caps search results offered as buttons; beyond that
	// the user is asked to type more of the name.
	maxSearchButtons = 12
)

// Run long-polls for updates until ctx is cancelled. The update offset is
// stored, so a restart neither replays nor skips updates.
func (b *Bot) Run(ctx context.Context) {
	offset := int64(0)
	if v, err := b.store.Meta(ctx, offsetKey); err == nil && v != "" {
		offset, _ = strconv.ParseInt(v, 10, 64)
	}
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		updates, err := b.api.GetUpdates(ctx, offset, pollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var apiErr *telegram.APIError
			if errors.As(err, &apiErr) && apiErr.Code == http.StatusUnauthorized {
				log.Printf("bot: Telegram rejected the bot token; the bot is disabled (the website keeps running)")
				return
			}
			if errors.As(err, &apiErr) && apiErr.Code == http.StatusConflict {
				log.Printf("bot: another instance is polling this bot (409); run only one replica")
			} else {
				log.Printf("bot: getUpdates: %v (retrying in %s)", err, backoff)
			}
			if sleep(ctx, backoff) != nil {
				return
			}
			backoff = min(backoff*2, time.Minute)
			continue
		}
		backoff = 5 * time.Second
		for _, u := range updates {
			b.Handle(ctx, u)
			offset = u.UpdateID + 1
			if err := b.store.SetMeta(ctx, offsetKey, strconv.FormatInt(offset, 10)); err != nil {
				log.Printf("bot: save offset: %v", err)
			}
		}
	}
}

// Handle processes one update. A failure is logged, never fatal: one bad
// update must not stop the bot for everyone else.
func (b *Bot) Handle(ctx context.Context, u telegram.Update) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("bot: panic handling update %d: %v", u.UpdateID, r)
		}
	}()
	var err error
	switch {
	case u.CallbackQuery != nil:
		err = b.handleCallback(ctx, u.CallbackQuery)
	case u.Message != nil && u.Message.Text != "":
		err = b.handleMessage(ctx, u.Message)
	}
	if err != nil {
		log.Printf("bot: update %d: %v", u.UpdateID, err)
	}
}

func (b *Bot) handleMessage(ctx context.Context, m *telegram.Message) error {
	chat := m.Chat.ID
	text := strings.TrimSpace(m.Text)
	if !strings.HasPrefix(text, "/") {
		// In groups, only commands: otherwise every message would be read
		// as a concelho search.
		if m.Chat.Type != "private" {
			return nil
		}
		return b.search(ctx, chat, text)
	}

	cmd, arg, _ := strings.Cut(text, " ")
	cmd, _, _ = strings.Cut(strings.ToLower(cmd), "@") // "/listar@AlertasBot" in groups
	arg = strings.TrimSpace(arg)

	switch cmd {
	case "/start":
		if c, ok := ipma.ConcelhoByID(arg); ok { // deep link from the website
			return b.subscribe(ctx, chat, 0, c, ipma.Yellow, true)
		}
		return b.send(ctx, chat, b.helpText(), nil)
	case "/subscrever":
		if arg != "" {
			return b.search(ctx, chat, arg)
		}
		return b.showDistricts(ctx, chat, 0)
	case "/listar", "/remover":
		return b.showList(ctx, chat, 0)
	case "/avisos":
		return b.showCurrent(ctx, chat)
	case "/parar":
		return b.send(ctx, chat,
			"Deixar de receber avisos e apagar os seus dados (todos os concelhos que segue)?",
			keyboard(row(button("Sim, apagar tudo", "stop:yes"), button("Cancelar", "stop:no"))))
	case "/ajuda", "/help":
		return b.send(ctx, chat, b.helpText(), nil)
	}
	return b.send(ctx, chat, "Não conheço esse comando.\n\n"+b.helpText(), nil)
}

func (b *Bot) handleCallback(ctx context.Context, q *telegram.CallbackQuery) error {
	if q.Message == nil {
		return b.api.AnswerCallbackQuery(ctx, q.ID, "")
	}
	chat, msg := q.Message.Chat.ID, q.Message.MessageID
	kind, arg, _ := strings.Cut(q.Data, ":")
	toast := ""
	var err error

	switch kind {
	case "menu", "reg": // "reg:…" buttons from the old region menu may still be in chats
		err = b.showDistricts(ctx, chat, msg)
	case "dis":
		err = b.showConcelhos(ctx, chat, msg, arg)
	case "list", "ext": // "ext:…" buttons from the old /extra screen may still be in chats
		err = b.showList(ctx, chat, msg)
	case "sub":
		if c, ok := ipma.ConcelhoByID(arg); ok {
			err = b.subscribe(ctx, chat, msg, c, ipma.Yellow, true)
			toast = "Subscrito"
		}
	case "lvl":
		id, lvl, _ := strings.Cut(arg, ":")
		c, ok := ipma.ConcelhoByID(id)
		level := ipma.Level(lvl)
		if ok && level.Rank() > 0 {
			err = b.subscribe(ctx, chat, msg, c, level, false)
			toast = "Nível: " + notify.MinLevelLabel(level)
		}
	case "del":
		if _, err = b.store.Unsubscribe(ctx, chat, arg); err == nil {
			err = b.showList(ctx, chat, msg)
			toast = "Removido"
		}
	case "stop":
		if arg == "yes" {
			if _, err = b.store.DeleteChat(ctx, chat); err == nil {
				err = b.show(ctx, chat, msg, "Apaguei os seus dados. Não vai receber mais avisos.\n\nPode voltar quando quiser com /subscrever.", nil)
			}
		} else {
			err = b.show(ctx, chat, msg, "Nada foi apagado.", nil)
		}
	}
	// Always answer, or the button keeps spinning on the user's screen.
	if aerr := b.api.AnswerCallbackQuery(ctx, q.ID, toast); err == nil {
		err = aerr
	}
	return err
}

// --- Screens ---

func (b *Bot) helpText() string {
	var s strings.Builder
	s.WriteString("<b>Alertas Meteorológicos</b>\n\n")
	s.WriteString("Escreva o nome do seu concelho ou use:\n")
	for _, c := range CommandOrder {
		fmt.Fprintf(&s, "/%s — %s\n", c, Commands[c])
	}
	s.WriteString("\nRecebe uma mensagem quando há um aviso novo ou agravado para o seu concelho ")
	s.WriteString("(só Portugal continental).\n\n")
	s.WriteString("Privacidade: guardamos só o identificador desta conversa e os concelhos escolhidos. /parar apaga tudo.\n\n")
	s.WriteString("Dados: IPMA.")
	return s.String()
}

func (b *Bot) showDistricts(ctx context.Context, chat int64, msg int) error {
	var buttons []telegram.InlineKeyboardButton
	for _, d := range districts {
		buttons = append(buttons, button(d.name, "dis:"+d.slug))
	}
	return b.show(ctx, chat, msg, "Escolha o distrito:", keyboard(grid(buttons, 3)...))
}

func (b *Bot) showConcelhos(ctx context.Context, chat int64, msg int, districtSlug string) error {
	d, ok := districtBySlug[districtSlug]
	if !ok {
		return b.showDistricts(ctx, chat, msg)
	}
	var buttons []telegram.InlineKeyboardButton
	for _, c := range d.concelhos {
		buttons = append(buttons, button(c.Name, "sub:"+c.ID))
	}
	rows := grid(buttons, 2)
	rows = append(rows, row(button("« Voltar", "menu")))
	return b.show(ctx, chat, msg, fmt.Sprintf("Escolha o concelho (%s):", html.EscapeString(d.name)), keyboard(rows...))
}

func (b *Bot) search(ctx context.Context, chat int64, query string) error {
	found := ipma.FindConcelhos(query)
	q := html.EscapeString(query)
	switch {
	case len(found) == 1:
		return b.subscribe(ctx, chat, 0, found[0], ipma.Yellow, true)
	case len(found) == 0:
		return b.send(ctx, chat, fmt.Sprintf("Não encontrei nenhum concelho com «%s».\n\nUse /subscrever para escolher numa lista.", q), nil)
	case len(found) > maxSearchButtons:
		return b.send(ctx, chat, fmt.Sprintf("Há %d concelhos com «%s». Escreva mais letras do nome completo, ou use /subscrever para escolher numa lista.", len(found), q), nil)
	}
	var buttons []telegram.InlineKeyboardButton
	for _, c := range found {
		buttons = append(buttons, button(c.Label, "sub:"+c.ID))
	}
	return b.send(ctx, chat, fmt.Sprintf("Qual destes concelhos (pesquisa «%s»)?", q), keyboard(grid(buttons, 2)...))
}

// subscribe saves the subscription and shows the confirmation (in place of
// msg when it's a button press). On a new subscription it also sends any
// warnings already in force or forecast for that concelho.
func (b *Bot) subscribe(ctx context.Context, chat int64, msg int, c ipma.Concelho, level ipma.Level, showCurrent bool) error {
	if err := b.store.Subscribe(ctx, chat, c.ID, level); err != nil {
		return err
	}
	text := fmt.Sprintf("✅ Vai receber avisos para <b>%s</b>.\nNível mínimo: <b>%s</b>.\n\n"+
		"ℹ️ O IPMA não emite avisos por concelho. Vai receber todos os avisos para: <i>%s</i>.",
		html.EscapeString(c.Label), notify.MinLevelLabel(level), html.EscapeString(notify.AreasPhrase(c)))

	var levels []telegram.InlineKeyboardButton
	for _, l := range []ipma.Level{ipma.Yellow, ipma.Orange, ipma.Red} {
		label := map[ipma.Level]string{ipma.Yellow: "Amarelo+", ipma.Orange: "Laranja+", ipma.Red: "Só vermelho"}[l]
		if l == level {
			label = "✓ " + label
		}
		levels = append(levels, button(label, "lvl:"+c.ID+":"+string(l)))
	}
	kb := keyboard(levels, row(button("➕ Outro concelho", "menu"), button("📋 Os meus concelhos", "list")))
	if err := b.show(ctx, chat, msg, text, kb); err != nil {
		return err
	}
	if !showCurrent {
		return nil
	}
	sub := []store.Subscription{{ChatID: chat, Concelho: c.ID, MinLevel: level}}
	return b.sendCurrent(ctx, chat, sub, "<b>Avisos em vigor e previstos</b>", "")
}

func (b *Bot) showList(ctx context.Context, chat int64, msg int) error {
	subs, err := b.store.Subscriptions(ctx, chat)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return b.show(ctx, chat, msg, "Ainda não segue nenhum concelho.\n\nEscreva o nome do seu concelho ou use /subscrever.",
			keyboard(row(button("➕ Adicionar concelho", "menu"))))
	}
	var s strings.Builder
	s.WriteString("<b>Os seus concelhos</b>\n")
	var rows [][]telegram.InlineKeyboardButton
	for _, sub := range subs {
		c, ok := ipma.ConcelhoByID(sub.Concelho)
		name := sub.Concelho
		if ok {
			name = c.Label
		}
		fmt.Fprintf(&s, "• %s — %s\n", html.EscapeString(name), notify.MinLevelLabel(sub.MinLevel))
		rows = append(rows, row(button("❌ Remover "+name, "del:"+sub.Concelho)))
	}
	rows = append(rows, row(button("➕ Adicionar concelho", "menu")))
	return b.show(ctx, chat, msg, s.String(), keyboard(rows...))
}

func (b *Bot) showCurrent(ctx context.Context, chat int64) error {
	subs, err := b.store.Subscriptions(ctx, chat)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return b.send(ctx, chat, "Ainda não segue nenhum concelho. Escreva o nome do seu concelho ou use /subscrever.", nil)
	}
	return b.sendCurrent(ctx, chat, subs, "<b>Avisos em vigor e previstos para os seus concelhos</b>",
		"Sem avisos para os seus concelhos neste momento. 🌤️")
}

// sendCurrent sends the warnings and the site's own alerts that match subs
// and haven't ended (in force or upcoming), together; when there are none it
// sends empty (if not "").
func (b *Bot) sendCurrent(ctx context.Context, chat int64, subs []store.Subscription, header, empty string) error {
	snap, ok := b.snaps.Snapshot()
	if !ok {
		if empty == "" {
			return nil
		}
		return b.send(ctx, chat, "Ainda não consegui obter os avisos do IPMA. Tente daqui a uns minutos.", nil)
	}
	var alerts []forecast.Alert
	var rules []forecast.Rule
	if b.alerts != nil {
		if as, ok := b.alerts.Snapshot(); ok {
			alerts, rules = as.Alerts, as.Rules
		}
	}
	now := time.Now()
	ms := notify.Current(snap.Warnings, alerts, rules, subs, chat, now)
	if len(ms) == 0 {
		if empty == "" {
			return nil
		}
		return b.send(ctx, chat, empty, nil)
	}
	for _, m := range notify.Render(header, ms, now) {
		id, err := b.api.SendMessage(ctx, chat, m.Text, nil)
		if err != nil {
			return err
		}
		// Cleaned up with the notifications once everything in it ends; a
		// newer copy of a notification (this one) replaces the older one.
		if err := b.store.RecordSent(ctx, chat, id, now, notify.SentItems(m.Items)); err != nil {
			log.Printf("bot: chat %d: remember message %d: %v", chat, id, err)
		}
	}
	return nil
}

// --- Helpers ---

func (b *Bot) send(ctx context.Context, chat int64, text string, kb *telegram.InlineKeyboardMarkup) error {
	_, err := b.api.SendMessage(ctx, chat, text, kb)
	return err
}

// show edits msg in place when there is one (button presses), and falls
// back to a new message if editing fails (e.g. the message is too old).
func (b *Bot) show(ctx context.Context, chat int64, msg int, text string, kb *telegram.InlineKeyboardMarkup) error {
	if msg != 0 {
		if err := b.api.EditMessageText(ctx, chat, msg, text, kb); err == nil {
			return nil
		}
	}
	return b.send(ctx, chat, text, kb)
}

func button(text, data string) telegram.InlineKeyboardButton {
	return telegram.InlineKeyboardButton{Text: text, CallbackData: data}
}

func row(bs ...telegram.InlineKeyboardButton) []telegram.InlineKeyboardButton { return bs }

func keyboard(rows ...[]telegram.InlineKeyboardButton) *telegram.InlineKeyboardMarkup {
	return &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func grid(bs []telegram.InlineKeyboardButton, cols int) [][]telegram.InlineKeyboardButton {
	var rows [][]telegram.InlineKeyboardButton
	for i := 0; i < len(bs); i += cols {
		rows = append(rows, bs[i:min(i+cols, len(bs))])
	}
	return rows
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// district groups concelhos for the menus.
type district struct {
	slug, name string
	concelhos  []ipma.Concelho
}

// districts is in ipma.Concelhos order (by INE code), which puts the
// districts in alphabetical order.
var districts, districtBySlug = func() ([]*district, map[string]*district) {
	var list []*district
	bySlug := map[string]*district{}
	for _, c := range ipma.Concelhos {
		slug := ipma.Slug(c.District)
		d, ok := bySlug[slug]
		if !ok {
			d = &district{slug: slug, name: c.District}
			bySlug[slug] = d
			list = append(list, d)
		}
		d.concelhos = append(d.concelhos, c)
	}
	return list, bySlug
}()
