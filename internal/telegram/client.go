// Package telegram is a minimal Telegram Bot API client: just the handful of
// methods this app uses, over plain net/http.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client calls the Bot API with one bot token.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// New returns a client for api.telegram.org (or baseURL, for tests).
func New(token, baseURL string) *Client {
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		// Long polling holds requests open for up to getUpdatesTimeout; the
		// per-request context sets the real deadline, this is a backstop.
		http: &http.Client{Timeout: 90 * time.Second},
	}
}

// APIError is an error response from the Bot API.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int // seconds, set on 429 Too Many Requests
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram API error %d: %s", e.Code, e.Description)
}

// IsBlocked reports whether err means the chat can't receive messages any
// more (user blocked the bot, deleted their account, or the chat is gone),
// so the subscriber should be dropped.
func IsBlocked(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Code == http.StatusForbidden {
		return true
	}
	return apiErr.Code == http.StatusBadRequest && strings.Contains(strings.ToLower(apiErr.Description), "chat not found")
}

// IsMessageGone reports whether err means the message to edit or delete no
// longer exists (the user deleted it, or cleared the chat): nothing to do.
func IsMessageGone(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusBadRequest {
		return false
	}
	d := strings.ToLower(apiErr.Description)
	return strings.Contains(d, "message to delete not found") || strings.Contains(d, "message to edit not found")
}

// IsTransient reports whether err is worth trying again later: a network
// failure, a 429, or a server error. Any other API error is a refusal.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return true
	}
	return apiErr.Code == http.StatusTooManyRequests || apiErr.Code >= 500
}

// RetryAfter returns how long Telegram asked us to wait, if err is a 429.
func RetryAfter(err error) (time.Duration, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == http.StatusTooManyRequests {
		return time.Duration(max(apiErr.RetryAfter, 1)) * time.Second, true
	}
	return 0, false
}

type response struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call POSTs params as JSON to a Bot API method and decodes the result.
func (c *Client) call(ctx context.Context, method string, params, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("%s: encode params: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/bot"+c.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return c.redact(fmt.Errorf("%s: build request: %w", method, err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error includes the full URL, token and all.
		return c.redact(fmt.Errorf("%s: %w", method, err))
	}
	defer resp.Body.Close()

	var r response
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return fmt.Errorf("%s: HTTP %d, undecodable response: %w", method, resp.StatusCode, err)
	}
	if !r.OK {
		code := r.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{Code: code, Description: r.Description, RetryAfter: r.Parameters.RetryAfter}
	}
	if result != nil {
		if err := json.Unmarshal(r.Result, result); err != nil {
			return fmt.Errorf("%s: decode result: %w", method, err)
		}
	}
	return nil
}

// redact strips the bot token from an error message so it can't end up in
// logs. The wrapped error chain is dropped on purpose: unwrapping it would
// hand the token back.
func (c *Client) redact(err error) error {
	if c.token == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), c.token, "<token>"))
}

// --- Types (only the fields this app reads) ---

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type Message struct {
	MessageID int    `json:"message_id"`
	From      *User  `json:"from"`
	Chat      Chat   `json:"chat"`
	Text      string `json:"text"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	URL          string `json:"url,omitempty"`
}

type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

// --- Methods ---

// GetMe returns the bot's own user, mainly for its username.
func (c *Client) GetMe(ctx context.Context) (User, error) {
	var u User
	err := c.call(ctx, "getMe", struct{}{}, &u)
	return u, err
}

// GetUpdates long-polls for updates after offset, waiting up to timeout.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	params := map[string]any{
		"offset":          offset,
		"timeout":         int(timeout.Seconds()),
		"allowed_updates": []string{"message", "callback_query"},
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+15*time.Second)
	defer cancel()
	var updates []Update
	err := c.call(ctx, "getUpdates", params, &updates)
	return updates, err
}

// SendMessage sends an HTML-formatted message, optionally with buttons, and
// returns its message id (so it can be edited or deleted later).
func (c *Client) SendMessage(ctx context.Context, chatID int64, html string, markup *InlineKeyboardMarkup) (int, error) {
	params := map[string]any{
		"chat_id":              chatID,
		"text":                 html,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if markup != nil {
		params["reply_markup"] = markup
	}
	var m Message
	err := c.call(ctx, "sendMessage", params, &m)
	return m.MessageID, err
}

// DeleteMessage deletes one of the bot's messages. Telegram only allows it
// for messages sent less than 48 hours ago; older ones can still be edited.
func (c *Client) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	return c.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

// EditMessageText replaces a message's text and buttons (used to step
// through the area → concelho menus in place).
func (c *Client) EditMessageText(ctx context.Context, chatID int64, messageID int, html string, markup *InlineKeyboardMarkup) error {
	params := map[string]any{
		"chat_id":              chatID,
		"message_id":           messageID,
		"text":                 html,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if markup != nil {
		params["reply_markup"] = markup
	}
	err := c.call(ctx, "editMessageText", params, nil)
	// Pressing the same button twice "edits" to identical content, which
	// Telegram reports as an error. Nothing is wrong.
	var apiErr *APIError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.Description, "message is not modified") {
		return nil
	}
	return err
}

// AnswerCallbackQuery stops the button's loading spinner, optionally with a
// short toast.
func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

// SetMyCommands publishes the command list shown in Telegram's "/" menu.
func (c *Client) SetMyCommands(ctx context.Context, commands map[string]string, order []string) error {
	type cmd struct {
		Command     string `json:"command"`
		Description string `json:"description"`
	}
	list := make([]cmd, 0, len(order))
	for _, name := range order {
		list = append(list, cmd{name, commands[name]})
	}
	return c.call(ctx, "setMyCommands", map[string]any{"commands": list}, nil)
}
