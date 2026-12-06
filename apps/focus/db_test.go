package focus

import (
	"context"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func focusDB(t *testing.T) *settings.Store {
	t.Helper()
	return settings.Open(memfs.New("GODEEPDATA"))
}

func TestFocusDB(t *testing.T) {
	ctx := context.Background()
	st := focusDB(t)
	now := time.Now()

	if _, err := AddBlock(ctx, st, "https://Reddit.com/r/go"); err != nil {
		t.Fatal(err)
	}
	if _, err := AddAllow(ctx, st, "old.reddit.com", now); err != nil {
		t.Fatal(err)
	}
	p, err := Load(ctx, st)
	if err != nil || len(p.Block) != 1 || p.Block[0] != "reddit.com" || p.Allow[0] != "old.reddit.com" || p.Active {
		t.Fatalf("load: %+v %v", p, err)
	}
	res, err := st.Query(ctx, "SELECT host FROM focus_block", false)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != "reddit.com" {
		t.Fatalf("view: %+v %v", res, err)
	}

	end := now.Add(time.Hour)
	p, err = Begin(ctx, st, now, end)
	if err != nil || !p.Active || !p.End.Equal(end.UTC()) {
		t.Fatalf("begin: %+v %v", p, err)
	}
	if _, err := RemoveBlock(ctx, st, "reddit.com", now); err == nil {
		t.Fatal("the block list shrank during a block")
	}
	if _, err := AddAllow(ctx, st, "news.ycombinator.com", now); err == nil {
		t.Fatal("the allow list grew during a block")
	}
	if _, err := AddBlock(ctx, st, "news.ycombinator.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Begin(ctx, st, now, now.Add(30*time.Minute)); err == nil {
		t.Fatal("the block was shortened")
	}
	later := now.Add(2 * time.Hour)
	if _, err := Begin(ctx, st, now, later); err != nil {
		t.Fatal(err)
	}
	if err := ClearExpired(ctx, st, now); err != nil {
		t.Fatal(err)
	}
	p, err = Load(ctx, st)
	if err != nil || !p.Active || !p.End.Equal(later.UTC()) {
		t.Fatalf("a live block was cleared: %+v %v", p, err)
	}
	if err := End(ctx, st, now); err == nil {
		t.Fatal("stop succeeded early")
	}

	past := now.Add(-time.Minute)
	if err := st.Put(ctx, settings.FocusSession, SessionKey, Session{Start: past.Add(-time.Hour), End: past}); err != nil {
		t.Fatal(err)
	}
	if err := ClearExpired(ctx, st, now); err != nil {
		t.Fatal(err)
	}
	p, err = Load(ctx, st)
	if err != nil || p.Active || !p.End.IsZero() {
		t.Fatalf("expired block stayed: %+v %v", p, err)
	}
	if _, err := RemoveBlock(ctx, st, "reddit.com", now); err != nil {
		t.Fatal(err)
	}
}

func TestClearExpiredLeavesANewBlock(t *testing.T) {
	ctx := context.Background()
	st := focusDB(t)
	now := time.Now()
	if _, err := AddBlock(ctx, st, "example.com"); err != nil {
		t.Fatal(err)
	}
	// The row that ClearExpired saw has already been replaced.
	old := now.Add(-time.Minute)
	if err := st.Put(ctx, settings.FocusSession, SessionKey, Session{Start: old.Add(-time.Hour), End: old}); err != nil {
		t.Fatal(err)
	}
	it, _, err := st.Lookup(ctx, settings.FocusSession, SessionKey)
	if err != nil {
		t.Fatal(err)
	}
	fresh := now.Add(time.Hour)
	if err := st.Put(ctx, settings.FocusSession, SessionKey, Session{Start: now, End: fresh}); err != nil {
		t.Fatal(err)
	}
	// Delete using the expired end would be wrong if it matched the new row.
	// ClearExpired reads the row that is there now, sees a future end, and keeps it.
	if err := ClearExpired(ctx, st, now); err != nil {
		t.Fatal(err)
	}
	p, err := Load(ctx, st)
	if err != nil || !p.Active || !p.End.Equal(fresh.UTC()) {
		t.Fatalf("new block: %+v %v (old row %s)", p, err, it.Value)
	}
}
