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
	// 2: extra alerts (the site's own thresholds; low humidity only since 2026-11-09), opt-in
	// per chat, and the ones already notified.
	`ALTER TABLE subscribers ADD COLUMN extra INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE alert_state (
		key      TEXT PRIMARY KEY,
		level    TEXT NOT NULL,
		end_time TEXT NOT NULL
	);`,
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

// ExtraSubscriptions returns the subscriptions of chats that opted in to
// extra alerts.
func (s *Store) ExtraSubscriptions(ctx context.Context) ([]Subscription, error) {
	return s.querySubs(ctx, `SELECT s.chat_id, s.concelho, s.min_level FROM subscriptions s
		JOIN subscribers c ON c.chat_id = s.chat_id WHERE c.extra = 1 ORDER BY s.chat_id, s.rowid`)
}

// SetExtra turns extra alerts on or off for a chat. It reports false when
// the chat follows no concelho (there is nothing to attach the choice to).
func (s *Store) SetExtra(ctx context.Context, chatID int64, on bool) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE subscribers SET extra = ? WHERE chat_id = ?`, on, chatID)
	if err != nil {
		return false, fmt.Errorf("set extra: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Extra reports whether a chat receives extra alerts.
func (s *Store) Extra(ctx context.Context, chatID int64) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT extra FROM subscribers WHERE chat_id = ?`, chatID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return on, err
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
