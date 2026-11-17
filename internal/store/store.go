// Package store keeps the app's state in SQLite: Telegram subscribers and
// their concelho subscriptions, the warnings already notified, and small
// bits of bookkeeping (the Telegram update offset).
//
// It uses modernc.org/sqlite, a pure-Go driver, so the binary still builds
// with CGO_ENABLED=0 for the distroless image.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"

	_ "modernc.org/sqlite"
)

// migrations run in order; PRAGMA user_version records how many have run.
// Never edit one that has shipped: append a new one.
var migrations = []string{
	`CREATE TABLE subscribers (
		chat_id    INTEGER PRIMARY KEY,
		created_at TEXT NOT NULL
	);
	CREATE TABLE subscriptions (
		chat_id    INTEGER NOT NULL REFERENCES subscribers(chat_id) ON DELETE CASCADE,
		concelho   TEXT NOT NULL,
		min_level  TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (chat_id, concelho)
	);
	CREATE TABLE warning_state (
		key      TEXT PRIMARY KEY,
		level    TEXT NOT NULL,
		end_time TEXT NOT NULL
	);
	CREATE TABLE meta (
		k TEXT PRIMARY KEY,
		v TEXT NOT NULL
	);`,
	// 2: the site's own alerts (low humidity only since 2026-11-09): an opt-in
	// flag per chat, and the ones already notified. The opt-in (/extra) was
	// dropped on 2026-11-12; every subscriber gets them, so subscribers.extra
	// is no longer read. Applied migrations never change, so it stays.
	`ALTER TABLE subscribers ADD COLUMN extra INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE alert_state (
		key      TEXT PRIMARY KEY,
		level    TEXT NOT NULL,
		end_time TEXT NOT NULL
	);`,
	// 3: the alert messages sent, and what each one is about, so they can be
	// deleted (or, past Telegram's 48 h limit, shortened) once everything in
	// them has ended or been replaced by a newer message.
	`CREATE TABLE sent_messages (
		chat_id    INTEGER NOT NULL REFERENCES subscribers(chat_id) ON DELETE CASCADE,
		message_id INTEGER NOT NULL,
		sent_at    TEXT NOT NULL,
		PRIMARY KEY (chat_id, message_id)
	);
	CREATE TABLE sent_items (
		chat_id    INTEGER NOT NULL,
		message_id INTEGER NOT NULL,
		kind       TEXT NOT NULL,
		key        TEXT NOT NULL,
		label      TEXT NOT NULL,
		end_time   TEXT NOT NULL,
		replaced   INTEGER NOT NULL DEFAULT 0,
		FOREIGN KEY (chat_id, message_id) REFERENCES sent_messages (chat_id, message_id) ON DELETE CASCADE
	);
	CREATE INDEX sent_items_message ON sent_items (chat_id, message_id);
	CREATE INDEX sent_items_key ON sent_items (kind, key);`,
}

// Store wraps the SQLite database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Subscription is one chat following one concelho.
type Subscription struct {
	ChatID   int64
	Concelho string // ipma.Concelho.ID
	MinLevel ipma.Level
}

// Open opens (creating if needed) the database at path and migrates it.
func Open(path string) (*Store, error) {
	// WAL lets reads proceed during a write; busy_timeout avoids spurious
	// "database is locked" errors; foreign keys make /parar cascade.
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// One connection: the app has a single writer (the bot and the notifier
	// take turns) and SQLite serializes writes anyway.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		// PRAGMA doesn't take bind parameters; i is our own integer.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: set version: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d: commit: %w", i+1, err)
		}
	}
	return nil
}

func (s *Store) stamp() string { return s.now().UTC().Format(time.RFC3339) }

// Subscribe adds (or updates the level of) a chat's subscription.
func (s *Store) Subscribe(ctx context.Context, chatID int64, concelho string, minLevel ipma.Level) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO subscribers (chat_id, created_at) VALUES (?, ?) ON CONFLICT DO NOTHING`,
		chatID, s.stamp()); err != nil {
		return fmt.Errorf("add subscriber: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO subscriptions (chat_id, concelho, min_level, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (chat_id, concelho) DO UPDATE SET min_level = excluded.min_level`,
		chatID, concelho, string(minLevel), s.stamp()); err != nil {
		return fmt.Errorf("add subscription: %w", err)
	}
	return tx.Commit()
}

// Unsubscribe removes one subscription; it reports whether one existed.
// A chat left with no subscriptions is removed entirely, so the database
// holds no chat ids it doesn't need.
func (s *Store) Unsubscribe(ctx context.Context, chatID int64, concelho string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM subscriptions WHERE chat_id = ? AND concelho = ?`, chatID, concelho)
	if err != nil {
		return false, fmt.Errorf("delete subscription: %w", err)
	}
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM subscribers WHERE chat_id = ? AND NOT EXISTS (SELECT 1 FROM subscriptions WHERE chat_id = ?)`,
		chatID, chatID); err != nil {
		return false, fmt.Errorf("delete empty subscriber: %w", err)
	}
	return n > 0, tx.Commit()
}

// DeleteChat removes a chat and all its subscriptions (/parar, or the user
// blocked the bot). It reports whether the chat existed.
func (s *Store) DeleteChat(ctx context.Context, chatID int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM subscribers WHERE chat_id = ?`, chatID)
	if err != nil {
		return false, fmt.Errorf("delete subscriber: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Subscriptions returns one chat's subscriptions, oldest first.
func (s *Store) Subscriptions(ctx context.Context, chatID int64) ([]Subscription, error) {
	return s.querySubs(ctx, `SELECT chat_id, concelho, min_level FROM subscriptions WHERE chat_id = ? ORDER BY rowid`, chatID)
}

// AllSubscriptions returns every subscription, for matching warnings to
// chats. At this project's scale (hundreds, not millions) one query per
// poll is simpler than an index by area.
func (s *Store) AllSubscriptions(ctx context.Context) ([]Subscription, error) {
	return s.querySubs(ctx, `SELECT chat_id, concelho, min_level FROM subscriptions ORDER BY chat_id, rowid`)
}

func (s *Store) querySubs(ctx context.Context, query string, args ...any) ([]Subscription, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query subscriptions: %w", err)
	}
	defer rows.Close()
	var out []Subscription
	for rows.Next() {
		var sub Subscription
		var lvl string
		if err := rows.Scan(&sub.ChatID, &sub.Concelho, &lvl); err != nil {
			return nil, err
		}
		sub.MinLevel = ipma.Level(lvl)
		out = append(out, sub)
	}
	return out, rows.Err()
}

// CountChats returns how many chats are subscribed (for logs).
func (s *Store) CountChats(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscribers`).Scan(&n)
	return n, err
}

// WarningState returns the warnings already seen (and notified).
func (s *Store) WarningState(ctx context.Context) (warnings.State, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, level FROM warning_state`)
	if err != nil {
		return nil, fmt.Errorf("query warning state: %w", err)
	}
	defer rows.Close()
	st := warnings.State{}
	for rows.Next() {
		var k, lvl string
		if err := rows.Scan(&k, &lvl); err != nil {
			return nil, err
		}
		st[k] = ipma.Level(lvl)
	}
	return st, rows.Err()
}

// SaveWarningState records the current warnings as seen, at their current
// level, and forgets warnings that ended before now. Entries are kept until
// they end even if IPMA drops them early, so a warning that briefly
// disappears from the feed isn't notified twice.
func (s *Store) SaveWarningState(ctx context.Context, current []ipma.Warning, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, w := range current {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO warning_state (key, level, end_time) VALUES (?, ?, ?)
			 ON CONFLICT (key) DO UPDATE SET level = excluded.level, end_time = excluded.end_time`,
			warnings.Key(w), string(w.Level), w.End.UTC().Format(time.RFC3339)); err != nil {
			return fmt.Errorf("save warning state: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM warning_state WHERE end_time <= ?`, now.UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("prune warning state: %w", err)
	}
	return tx.Commit()
}

// AlertState returns the extra alerts already notified.
func (s *Store) AlertState(ctx context.Context) (forecast.State, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, level FROM alert_state`)
	if err != nil {
		return nil, fmt.Errorf("query alert state: %w", err)
	}
	defer rows.Close()
	st := forecast.State{}
	for rows.Next() {
		var k, lvl string
		if err := rows.Scan(&k, &lvl); err != nil {
			return nil, err
		}
		st[k] = ipma.Level(lvl)
	}
	return st, rows.Err()
}

// SaveAlertState records the current extra alerts as notified and forgets
// those whose day is over. Like warnings, an alert that drops out of the
// forecast is remembered until its day ends, so it isn't sent twice if it
// comes back. A lower level never overwrites a higher one: escalation is
// measured against the most severe level already sent.
func (s *Store) SaveAlertState(ctx context.Context, current []forecast.Alert, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range current {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO alert_state (key, level, end_time) VALUES (?, ?, ?)
			 ON CONFLICT (key) DO UPDATE SET level = excluded.level
			 WHERE `+levelRankSQL("excluded.level")+` > `+levelRankSQL("alert_state.level"),
			forecast.Key(a), string(a.Level), a.Expires.UTC().Format(time.RFC3339)); err != nil {
			return fmt.Errorf("save alert state: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM alert_state WHERE end_time <= ?`, now.UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("prune alert state: %w", err)
	}
	return tx.Commit()
}

// levelRankSQL mirrors ipma.Level.Rank in SQL.
func levelRankSQL(col string) string {
	return `(CASE ` + col + ` WHEN 'yellow' THEN 1 WHEN 'orange' THEN 2 WHEN 'red' THEN 3 ELSE 0 END)`
}

// Meta reads a bookkeeping value; missing keys read as "".
func (s *Store) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM meta WHERE k = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta writes a bookkeeping value.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO meta (k, v) VALUES (?, ?) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, key, value)
	return err
}

// SentItem is one warning or alert inside a sent message.
type SentItem struct {
	Kind     string    // "warning" or "alert"
	Key      string    // warnings.Key or forecast.Key
	Label    string    // short plain-text description, for the "ended" edit
	End      time.Time // when it ends (extended if the source extends it)
	Replaced bool      // a newer message to the same chat covers it
}

// SentMessage is an alert message the bot sent, with what it is about.
type SentMessage struct {
	ChatID    int64
	MessageID int
	SentAt    time.Time
	Items     []SentItem
}

func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// RecordSent remembers a message and its items. Older messages to the same
// chat about the same items are marked replaced: the new one supersedes
// them (an escalation, or /avisos repeating a notification).
func (s *Store) RecordSent(ctx context.Context, chatID int64, messageID int, sentAt time.Time, items []SentItem) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sent_messages (chat_id, message_id, sent_at) VALUES (?, ?, ?)`,
		chatID, messageID, rfc(sentAt)); err != nil {
		return fmt.Errorf("record sent message: %w", err)
	}
	for _, it := range items {
		if _, err := tx.ExecContext(ctx,
			`UPDATE sent_items SET replaced = 1 WHERE chat_id = ? AND kind = ? AND key = ?`,
			chatID, it.Kind, it.Key); err != nil {
			return fmt.Errorf("mark replaced: %w", err)
		}
	}
	for _, it := range items {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO sent_items (chat_id, message_id, kind, key, label, end_time) VALUES (?, ?, ?, ?, ?, ?)`,
			chatID, messageID, it.Kind, it.Key, it.Label, rfc(it.End)); err != nil {
			return fmt.Errorf("record sent item: %w", err)
		}
	}
	return tx.Commit()
}

// ExtendSent moves the end of sent items of one kind to the latest known
// end, when the source extends them, so their messages aren't cleaned up
// while they still apply. Ends are never moved earlier.
func (s *Store) ExtendSent(ctx context.Context, kind string, ends map[string]time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, end := range ends {
		// RFC 3339 in UTC compares correctly as text.
		if _, err := tx.ExecContext(ctx,
			`UPDATE sent_items SET end_time = ? WHERE kind = ? AND key = ? AND end_time < ?`,
			rfc(end), kind, key, rfc(end)); err != nil {
			return fmt.Errorf("extend sent items: %w", err)
		}
	}
	return tx.Commit()
}

// DoneMessages returns the sent messages whose items have all ended (at
// now) or been replaced, oldest first, with their items.
func (s *Store) DoneMessages(ctx context.Context, now time.Time) ([]SentMessage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.chat_id, m.message_id, m.sent_at, i.kind, i.key, i.label, i.end_time, i.replaced
		 FROM sent_messages m JOIN sent_items i USING (chat_id, message_id)
		 WHERE NOT EXISTS (
			SELECT 1 FROM sent_items o
			WHERE o.chat_id = m.chat_id AND o.message_id = m.message_id AND o.replaced = 0 AND o.end_time > ?)
		 ORDER BY m.sent_at, m.chat_id, m.message_id, i.rowid`, rfc(now))
	if err != nil {
		return nil, fmt.Errorf("query done messages: %w", err)
	}
	defer rows.Close()
	var out []SentMessage
	for rows.Next() {
		var (
			m             SentMessage
			it            SentItem
			sentAt, endAt string
		)
		if err := rows.Scan(&m.ChatID, &m.MessageID, &sentAt, &it.Kind, &it.Key, &it.Label, &endAt, &it.Replaced); err != nil {
			return nil, err
		}
		if m.SentAt, err = time.Parse(time.RFC3339, sentAt); err != nil {
			return nil, fmt.Errorf("sent_at %q: %w", sentAt, err)
		}
		if it.End, err = time.Parse(time.RFC3339, endAt); err != nil {
			return nil, fmt.Errorf("end_time %q: %w", endAt, err)
		}
		if n := len(out); n > 0 && out[n-1].ChatID == m.ChatID && out[n-1].MessageID == m.MessageID {
			out[n-1].Items = append(out[n-1].Items, it)
			continue
		}
		m.Items = []SentItem{it}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ForgetSent stops tracking a message (deleted, shortened, or given up on).
func (s *Store) ForgetSent(ctx context.Context, chatID int64, messageID int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sent_messages WHERE chat_id = ? AND message_id = ?`, chatID, messageID)
	if err != nil {
		return fmt.Errorf("forget sent message: %w", err)
	}
	return nil
}
