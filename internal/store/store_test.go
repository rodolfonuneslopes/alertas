package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/warnings"
)

var ctx = context.Background()

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestSubscribeListUnsubscribe(t *testing.T) {
	s, _ := open(t)

	must(t, s.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, s.Subscribe(ctx, 1, "cascais", ipma.Orange))
	must(t, s.Subscribe(ctx, 2, "porto", ipma.Red))
	// Re-subscribing updates the level instead of duplicating.
	must(t, s.Subscribe(ctx, 1, "sintra", ipma.Red))

	subs, err := s.Subscriptions(ctx, 1)
	must(t, err)
	if len(subs) != 2 || subs[0].Concelho != "sintra" || subs[0].MinLevel != ipma.Red || subs[1].Concelho != "cascais" {
		t.Fatalf("chat 1 subscriptions: %+v", subs)
	}
	all, err := s.AllSubscriptions(ctx)
	must(t, err)
	if len(all) != 3 {
		t.Fatalf("want 3 subscriptions in total, got %+v", all)
	}

	removed, err := s.Unsubscribe(ctx, 1, "sintra")
	must(t, err)
	if !removed {
		t.Error("Unsubscribe reported nothing removed")
	}
	removed, err = s.Unsubscribe(ctx, 1, "sintra")
	must(t, err)
	if removed {
		t.Error("second Unsubscribe reported a removal")
	}
}

func TestUnsubscribeLastRemovesChat(t *testing.T) {
	s, _ := open(t)
	must(t, s.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	if _, err := s.Unsubscribe(ctx, 1, "sintra"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountChats(ctx); n != 0 {
		t.Errorf("chat with no subscriptions should be forgotten, %d chats left", n)
	}
}

func TestDeleteChatCascades(t *testing.T) {
	s, _ := open(t)
	must(t, s.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, s.Subscribe(ctx, 1, "cascais", ipma.Yellow))
	must(t, s.Subscribe(ctx, 2, "porto", ipma.Yellow))

	existed, err := s.DeleteChat(ctx, 1)
	must(t, err)
	if !existed {
		t.Error("DeleteChat reported no chat")
	}
	all, _ := s.AllSubscriptions(ctx)
	if len(all) != 1 || all[0].ChatID != 2 {
		t.Errorf("subscriptions left: %+v", all)
	}
	if existed, _ := s.DeleteChat(ctx, 1); existed {
		t.Error("deleting twice reported a chat")
	}
}

func TestWarningState(t *testing.T) {
	s, _ := open(t)
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

	st, err := s.WarningState(ctx)
	must(t, err)
	if len(st) != 0 {
		t.Fatalf("new database has state: %v", st)
	}

	active := ipma.Warning{AreaID: "LSB", Type: "Vento", Level: ipma.Yellow, Start: now.Add(-time.Hour), End: now.Add(time.Hour)}
	ended := ipma.Warning{AreaID: "PTO", Type: "Vento", Level: ipma.Red, Start: now.Add(-3 * time.Hour), End: now.Add(-time.Minute)}
	must(t, s.SaveWarningState(ctx, []ipma.Warning{active, ended}, now))

	st, err = s.WarningState(ctx)
	must(t, err)
	if len(st) != 1 || st[warnings.Key(active)] != ipma.Yellow {
		t.Errorf("want only the active warning, got %v", st)
	}

	// A level change updates the stored level.
	active.Level = ipma.Orange
	must(t, s.SaveWarningState(ctx, []ipma.Warning{active}, now))
	st, _ = s.WarningState(ctx)
	if st[warnings.Key(active)] != ipma.Orange {
		t.Errorf("level not updated: %v", st)
	}

	// Missing from the feed but not ended: kept.
	must(t, s.SaveWarningState(ctx, nil, now))
	if st, _ := s.WarningState(ctx); len(st) != 1 {
		t.Errorf("warning dropped before its end: %v", st)
	}
	// After its end: pruned.
	must(t, s.SaveWarningState(ctx, nil, now.Add(2*time.Hour)))
	if st, _ := s.WarningState(ctx); len(st) != 0 {
		t.Errorf("ended warning not pruned: %v", st)
	}
}

func TestMeta(t *testing.T) {
	s, _ := open(t)
	if v, err := s.Meta(ctx, "missing"); err != nil || v != "" {
		t.Fatalf("missing key: %q, %v", v, err)
	}
	must(t, s.SetMeta(ctx, "offset", "41"))
	must(t, s.SetMeta(ctx, "offset", "42"))
	if v, _ := s.Meta(ctx, "offset"); v != "42" {
		t.Errorf("got %q", v)
	}
}

func TestReopenKeepsDataAndSkipsMigrations(t *testing.T) {
	s, path := open(t)
	must(t, s.Subscribe(ctx, 7, "sintra", ipma.Yellow))
	s.Close()

	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	subs, _ := s2.Subscriptions(ctx, 7)
	if len(subs) != 1 {
		t.Errorf("data lost on reopen: %+v", subs)
	}
}

func TestExtra(t *testing.T) {
	s, _ := open(t)
	if ok, err := s.SetExtra(ctx, 1, true); err != nil || ok {
		t.Fatalf("a chat with no concelhos can't opt in: %v, %v", ok, err)
	}
	must(t, s.Subscribe(ctx, 1, "beja", ipma.Yellow))
	must(t, s.Subscribe(ctx, 1, "serpa", ipma.Orange))
	must(t, s.Subscribe(ctx, 2, "beja", ipma.Yellow))
	if on, _ := s.Extra(ctx, 1); on {
		t.Error("extra alerts must be off by default")
	}
	if ok, err := s.SetExtra(ctx, 1, true); err != nil || !ok {
		t.Fatalf("SetExtra: %v, %v", ok, err)
	}
	if on, _ := s.Extra(ctx, 1); !on {
		t.Error("extra not saved")
	}
	subs, err := s.ExtraSubscriptions(ctx)
	must(t, err)
	if len(subs) != 2 || subs[0].Concelho != "beja" || subs[1].Concelho != "serpa" || subs[1].MinLevel != ipma.Orange {
		t.Errorf("only chat 1's subscriptions expected: %+v", subs)
	}
	// Re-subscribing keeps the choice.
	must(t, s.Subscribe(ctx, 1, "moura", ipma.Yellow))
	if on, _ := s.Extra(ctx, 1); !on {
		t.Error("subscribing again reset extra")
	}
}

func TestAlertState(t *testing.T) {
	s, _ := open(t)
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	a := forecast.Alert{Concelho: "beja", Measure: forecast.Heat, Day: "2026-07-10", Level: ipma.Orange, Expires: now.Add(11 * time.Hour)}
	old := forecast.Alert{Concelho: "beja", Measure: forecast.Heat, Day: "2026-07-09", Level: ipma.Red, Expires: now.Add(-time.Hour)}
	must(t, s.SaveAlertState(ctx, []forecast.Alert{a, old}, now))
	st, err := s.AlertState(ctx)
	must(t, err)
	if len(st) != 1 || st[forecast.Key(a)] != ipma.Orange {
		t.Fatalf("want today's alert only: %v", st)
	}
	// A lower level doesn't overwrite the level already notified...
	a.Level = ipma.Yellow
	must(t, s.SaveAlertState(ctx, []forecast.Alert{a}, now))
	if st, _ := s.AlertState(ctx); st[forecast.Key(a)] != ipma.Orange {
		t.Errorf("downgrade overwrote state: %v", st)
	}
	// ...a higher one does.
	a.Level = ipma.Red
	must(t, s.SaveAlertState(ctx, []forecast.Alert{a}, now))
	if st, _ := s.AlertState(ctx); st[forecast.Key(a)] != ipma.Red {
		t.Errorf("escalation not saved: %v", st)
	}
	// Gone from the forecast: kept until the day ends, then pruned.
	must(t, s.SaveAlertState(ctx, nil, now.Add(time.Hour)))
	if st, _ := s.AlertState(ctx); len(st) != 1 {
		t.Errorf("dropped before its day ended: %v", st)
	}
	must(t, s.SaveAlertState(ctx, nil, now.Add(12*time.Hour)))
	if st, _ := s.AlertState(ctx); len(st) != 0 {
		t.Errorf("not pruned after its day: %v", st)
	}
}

func TestMigrateFromVersion1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", "file:"+path)
	must(t, err)
	_, err = db.Exec(migrations[0] + `; INSERT INTO subscribers VALUES (7, '2026-11-06T00:00:00Z');
		INSERT INTO subscriptions VALUES (7, 'sintra', 'yellow', '2026-11-06T00:00:00Z'); PRAGMA user_version = 1;`)
	must(t, err)
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s.Close()
	if subs, _ := s.Subscriptions(ctx, 7); len(subs) != 1 {
		t.Errorf("subscription lost in upgrade: %+v", subs)
	}
	if on, err := s.Extra(ctx, 7); err != nil || on {
		t.Errorf("existing chats must start with extra off: %v, %v", on, err)
	}
	if _, err := s.AlertState(ctx); err != nil {
		t.Errorf("alert_state missing after upgrade: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
