package notify

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rodolfonuneslopes/alertas/internal/forecast"
	"github.com/rodolfonuneslopes/alertas/internal/ipma"
	"github.com/rodolfonuneslopes/alertas/internal/store"
	"github.com/rodolfonuneslopes/alertas/internal/telegram"
)

// clock lets a test move the notifier's "now".
func clock(n *Notifier, at time.Time) *time.Time {
	now := at
	n.now = func() time.Time { return now }
	return &now
}

func TestCleanup_DeletesOnceEnded(t *testing.T) {
	n, st, fs := newNotifier(t)
	now := clock(n, morning)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, st.Subscribe(ctx, 2, "lagoa", ipma.Yellow))
	lsb := warning("LSB", ipma.Yellow, "Vento", 0, 3) // 15:00–18:00
	far := warning("FAR", ipma.Red, "Vento", 0, 2)    // 15:00–17:00
	must(t, n.Process(ctx, snap(lsb, far)))
	if len(fs.sent[1]) != 1 || len(fs.sent[2]) != 1 {
		t.Fatalf("sent: %v", fs.sent)
	}

	*now = t0.Add(time.Hour) // 16:00: both in force
	must(t, n.Process(ctx, snap(lsb, far)))
	if len(fs.deleted) != 0 {
		t.Fatalf("deleted while in force: %v", fs.deleted)
	}

	*now = t0.Add(2 * time.Hour) // 17:00: Faro's is over
	must(t, n.Process(ctx, snap(lsb)))
	if !slices.Equal(fs.deleted[2], []int{1}) || len(fs.deleted[1]) != 0 {
		t.Fatalf("want only chat 2's message deleted: %v", fs.deleted)
	}

	// IPMA extends Lisbon's to 20:00: at 19:00 the message stays.
	lsb.End = t0.Add(5 * time.Hour)
	*now = t0.Add(4 * time.Hour)
	must(t, n.Process(ctx, snap(lsb)))
	if len(fs.deleted[1]) != 0 {
		t.Fatalf("deleted although IPMA extended it: %v", fs.deleted)
	}
	*now = t0.Add(5 * time.Hour)
	must(t, n.Process(ctx, snap()))
	if !slices.Equal(fs.deleted[1], []int{1}) {
		t.Fatalf("want chat 1's message deleted at 20:00: %v", fs.deleted)
	}

	// Each message is cleaned once.
	ops := fs.cleanOps
	must(t, n.Cleanup(ctx))
	if fs.cleanOps != ops || len(fs.edited) != 0 {
		t.Errorf("cleaned twice: %d ops, edits %v", fs.cleanOps-ops, fs.edited)
	}
}

func TestCleanup_EscalationReplacesTheOlderMessage(t *testing.T) {
	n, st, fs := newNotifier(t)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Yellow, "Vento", 0, 9))))
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Orange, "Vento", 0, 9))))
	if len(fs.sent[1]) != 2 || !strings.Contains(fs.sent[1][1], "Agravado para laranja") {
		t.Fatalf("sent: %v", fs.sent[1])
	}
	if !slices.Equal(fs.deleted[1], []int{1}) {
		t.Errorf("the yellow message should go as soon as the orange one is sent: %v", fs.deleted)
	}
}

func TestCleanup_BundleWaitsForAll(t *testing.T) {
	n, st, fs := newNotifier(t)
	now := clock(n, morning)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	short, long := warning("LSB", ipma.Yellow, "Vento", 0, 1), warning("LSB", ipma.Yellow, "Chuva", 0, 6)
	must(t, n.Process(ctx, snap(short, long)))
	if len(fs.sent[1]) != 1 || !strings.HasPrefix(fs.sent[1][0], "<b>2 novos avisos</b>") {
		t.Fatalf("one message with both: %v", fs.sent[1])
	}
	*now = t0.Add(2 * time.Hour)
	must(t, n.Process(ctx, snap(long)))
	if len(fs.deleted) != 0 {
		t.Fatalf("the rain warning is still in force: %v", fs.deleted)
	}
	*now = t0.Add(6 * time.Hour)
	must(t, n.Process(ctx, snap()))
	if !slices.Equal(fs.deleted[1], []int{1}) {
		t.Errorf("both over: %v", fs.deleted)
	}
}

func TestCleanup_AlertsToo(t *testing.T) {
	n, st, fs := newNotifier(t)
	now := clock(n, morning)
	must(t, st.Subscribe(ctx, 1, "beja", ipma.Yellow))
	a := alert("beja", forecast.Dry, ipma.Yellow, 35) // 15:00–18:00
	must(t, n.ProcessAlerts(ctx, alertSnap(a)))
	// The next sweep moves its end to 19:00.
	a.End = t0.Add(4 * time.Hour)
	must(t, n.ProcessAlerts(ctx, alertSnap(a)))

	*now = t0.Add(3 * time.Hour) // 18:00
	must(t, n.Cleanup(ctx))
	if len(fs.deleted) != 0 {
		t.Fatalf("the forecast extended it: %v", fs.deleted)
	}
	*now = t0.Add(4 * time.Hour)
	must(t, n.Cleanup(ctx))
	if !slices.Equal(fs.deleted[1], []int{1}) {
		t.Errorf("over at 19:00: %v", fs.deleted)
	}
}

func TestCleanup_TooOldIsShortened(t *testing.T) {
	n, st, fs := newNotifier(t)
	now := clock(n, morning)
	must(t, st.Subscribe(ctx, 1, "sintra", ipma.Yellow))
	must(t, st.Subscribe(ctx, 1, "cascais", ipma.Yellow))
	// Issued two days ahead, lasting a day: over 48 h after it was sent.
	must(t, n.Process(ctx, snap(warning("LSB", ipma.Yellow, "Vento", 43, 67))))
	*now = t0.Add(67 * time.Hour)
	must(t, n.Process(ctx, snap()))
	if len(fs.deleted) != 0 || fs.cleanOps != 1 {
		t.Errorf("too old to delete; don't even try: %v (%d ops)", fs.deleted, fs.cleanOps)
	}
	want := "✅ <b>Terminado</b> · Aviso amarelo · Vento\nDistrito de Lisboa (Sintra e Cascais), dom 08"
	if got := fs.edited[1][1]; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFinishedText(t *testing.T) {
	now := t0
	items := []store.SentItem{
		{Label: "Aviso amarelo · Vento\nDistrito de Lisboa (Sintra), sex 06", End: t0.Add(-time.Hour)},
		{Label: "Aviso amarelo · Chuva\nDistrito de Lisboa (Sintra), sex 06", End: t0.Add(time.Hour), Replaced: true},
		{Label: "A & <B>", End: t0},
	}
	want := "✅ <b>Terminado</b> · Aviso amarelo · Vento\nDistrito de Lisboa (Sintra), sex 06\n\n" +
		"🔁 <b>Atualizado</b> (ver mensagem mais recente) · Aviso amarelo · Chuva\nDistrito de Lisboa (Sintra), sex 06\n\n" +
		"✅ <b>Terminado</b> · A &amp; &lt;B&gt;"
	if got := FinishedText(items, now); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCleanup_Errors(t *testing.T) {
	apiErr := func(code int, desc string) error { return &telegram.APIError{Code: code, Description: desc} }
	setup := func(t *testing.T, chats ...int64) (*Notifier, *store.Store, *fakeSender, *time.Time) {
		n, st, fs := newNotifier(t)
		now := clock(n, morning)
		for _, c := range chats {
			must(t, st.Subscribe(ctx, c, "sintra", ipma.Yellow))
		}
		must(t, n.Process(ctx, snap(warning("LSB", ipma.Yellow, "Vento", 0, 1))))
		*now = t0.Add(time.Hour)
		return n, st, fs, now
	}
	remaining := func(t *testing.T, st *store.Store, now time.Time) int {
		done, err := st.DoneMessages(ctx, now)
		must(t, err)
		return len(done)
	}

	t.Run("refused delete falls back to an edit", func(t *testing.T) {
		n, st, fs, now := setup(t, 1)
		fs.cleanErrs = []error{apiErr(400, "Bad Request: message can't be deleted for everyone")}
		must(t, n.Cleanup(ctx))
		if !strings.HasPrefix(fs.edited[1][1], "✅ <b>Terminado</b>") || remaining(t, st, *now) != 0 {
			t.Errorf("edits %v", fs.edited)
		}
	})
	t.Run("already deleted by the user", func(t *testing.T) {
		n, st, fs, now := setup(t, 1)
		fs.cleanErrs = []error{apiErr(400, "Bad Request: message to delete not found")}
		must(t, n.Cleanup(ctx))
		if fs.cleanOps != 1 || remaining(t, st, *now) != 0 {
			t.Errorf("want it forgotten without an edit: %d ops", fs.cleanOps)
		}
	})
	t.Run("transient error pauses until the next pass", func(t *testing.T) {
		n, st, fs, now := setup(t, 1, 2)
		fs.cleanErrs = []error{apiErr(502, "Bad Gateway")}
		must(t, n.Cleanup(ctx))
		if fs.cleanOps != 1 || remaining(t, st, *now) != 2 {
			t.Fatalf("want the pass stopped at the first failure, both kept: %d ops", fs.cleanOps)
		}
		must(t, n.Cleanup(ctx))
		if len(fs.deleted[1])+len(fs.deleted[2]) != 2 || remaining(t, st, *now) != 0 {
			t.Errorf("next pass: %v", fs.deleted)
		}
	})
	t.Run("blocked chat is removed", func(t *testing.T) {
		n, st, fs, now := setup(t, 1)
		fs.cleanErrs = []error{apiErr(403, "Forbidden: bot was blocked by the user")}
		must(t, n.Cleanup(ctx))
		if subs, _ := st.Subscriptions(ctx, 1); len(subs) != 0 || remaining(t, st, *now) != 0 {
			t.Errorf("chat kept: %v", subs)
		}
	})
	t.Run("other refusal: give up", func(t *testing.T) {
		n, st, fs, now := setup(t, 1)
		fs.cleanErrs = []error{apiErr(400, "Bad Request: can't delete"), apiErr(400, "Bad Request: message can't be edited")}
		must(t, n.Cleanup(ctx))
		if fs.cleanOps != 2 || remaining(t, st, *now) != 0 {
			t.Errorf("want delete, edit, then forgotten: %d ops", fs.cleanOps)
		}
	})
}
