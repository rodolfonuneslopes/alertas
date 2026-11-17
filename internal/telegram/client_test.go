package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const token = "123456:SECRET-token"

func fakeAPI(t *testing.T, handler func(method string, params map[string]any) (int, string)) *Client {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/bot" + token + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			t.Errorf("bad path %q", r.URL.Path)
		}
		var params map[string]any
		_ = json.NewDecoder(r.Body).Decode(&params)
		status, body := handler(strings.TrimPrefix(r.URL.Path, prefix), params)
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return New(token, ts.URL)
}

func TestSendMessage(t *testing.T) {
	var got map[string]any
	c := fakeAPI(t, func(method string, p map[string]any) (int, string) {
		if method != "sendMessage" {
			t.Errorf("method %q", method)
		}
		got = p
		return 200, `{"ok":true,"result":{"message_id":31,"chat":{"id":42,"type":"private"}}}`
	})
	markup := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "x", CallbackData: "y"}}}}
	id, err := c.SendMessage(context.Background(), 42, "<b>olá</b>", markup)
	if err != nil {
		t.Fatal(err)
	}
	if id != 31 {
		t.Errorf("message id %d, want 31", id)
	}
	if got["chat_id"].(float64) != 42 || got["text"] != "<b>olá</b>" || got["parse_mode"] != "HTML" || got["reply_markup"] == nil {
		t.Errorf("params: %v", got)
	}
}

func TestGetUpdates(t *testing.T) {
	c := fakeAPI(t, func(method string, p map[string]any) (int, string) {
		if p["offset"].(float64) != 10 {
			t.Errorf("offset %v", p["offset"])
		}
		return 200, `{"ok":true,"result":[
			{"update_id":10,"message":{"message_id":5,"chat":{"id":7,"type":"private"},"text":"/start sintra"}},
			{"update_id":11,"callback_query":{"id":"cb","from":{"id":7},"message":{"message_id":6,"chat":{"id":7}},"data":"sub:sintra"}}]}`
	})
	ups, err := c.GetUpdates(context.Background(), 10, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 2 || ups[0].Message.Text != "/start sintra" || ups[1].CallbackQuery.Data != "sub:sintra" {
		t.Errorf("updates: %+v", ups)
	}
}

func TestAPIErrors(t *testing.T) {
	cases := []struct {
		body        string
		status      int
		blocked     bool
		retry       bool
		retryAfterS int
		gone        bool
		transient   bool
	}{
		{`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, 403, true, false, 0, false, false},
		{`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, 400, true, false, 0, false, false},
		{`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`, 400, false, false, 0, false, false},
		{`{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`, 429, false, true, 7, false, true},
		{`{"ok":false,"error_code":400,"description":"Bad Request: message to delete not found"}`, 400, false, false, 0, true, false},
		{`{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`, 400, false, false, 0, true, false},
		{`{"ok":false,"error_code":400,"description":"Bad Request: message can't be deleted for everyone"}`, 400, false, false, 0, false, false},
		{`{"ok":false,"error_code":502,"description":"Bad Gateway"}`, 502, false, false, 0, false, true},
	}
	for _, tc := range cases {
		c := fakeAPI(t, func(string, map[string]any) (int, string) { return tc.status, tc.body })
		_, err := c.SendMessage(context.Background(), 1, "x", nil)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != tc.status {
			t.Fatalf("%s: want APIError %d, got %v", tc.body, tc.status, err)
		}
		if IsBlocked(err) != tc.blocked {
			t.Errorf("%s: IsBlocked = %v", tc.body, !tc.blocked)
		}
		d, ok := RetryAfter(err)
		if ok != tc.retry || (ok && d != time.Duration(tc.retryAfterS)*time.Second) {
			t.Errorf("%s: RetryAfter = %v, %v", tc.body, d, ok)
		}
		if IsMessageGone(err) != tc.gone {
			t.Errorf("%s: IsMessageGone = %v", tc.body, !tc.gone)
		}
		if IsTransient(err) != tc.transient {
			t.Errorf("%s: IsTransient = %v", tc.body, !tc.transient)
		}
	}
}

func TestDeleteMessage(t *testing.T) {
	var got map[string]any
	c := fakeAPI(t, func(method string, p map[string]any) (int, string) {
		if method != "deleteMessage" {
			t.Errorf("method %q", method)
		}
		got = p
		return 200, `{"ok":true,"result":true}`
	})
	if err := c.DeleteMessage(context.Background(), 42, 31); err != nil {
		t.Fatal(err)
	}
	if got["chat_id"].(float64) != 42 || got["message_id"].(float64) != 31 {
		t.Errorf("params: %v", got)
	}
}

func TestNetworkErrorDoesNotLeakToken(t *testing.T) {
	// Nothing listens on this port, so the request fails with a *url.Error
	// that would normally include the full URL.
	c := New(token, "http://127.0.0.1:1")
	_, err := c.SendMessage(context.Background(), 1, "x", nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("token leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "<token>") {
		t.Errorf("expected redacted URL in error, got %v", err)
	}
	if !IsTransient(err) {
		t.Error("a network failure is worth retrying later")
	}
}

func TestEditMessageNotModifiedIsNotAnError(t *testing.T) {
	c := fakeAPI(t, func(string, map[string]any) (int, string) {
		return 400, `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified: specified new message content and reply markup are exactly the same"}`
	})
	if err := c.EditMessageText(context.Background(), 1, 2, "x", nil); err != nil {
		t.Errorf("want nil, got %v", err)
	}
}
