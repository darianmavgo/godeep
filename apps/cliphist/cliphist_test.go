package cliphist

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"gioui.org/widget/material"

	"godeep/kernel/prog"
)

func TestStoreDeduplicatePinAndClear(t *testing.T) {
	ctx := context.Background()
	st := NewStore(nil)

	e1, err := st.Add(ctx, "first")
	if err != nil {
		t.Fatalf("Add first: %v", err)
	}
	e2, _ := st.Add(ctx, "second")
	e3, _ := st.Add(ctx, "third")

	// Pin "first" and verify it sorts ahead of newer unpinned entries.
	ok, err := st.Pin(ctx, e1.ID, true)
	if err != nil || !ok {
		t.Fatalf("Pin(%d) = %v, %v", e1.ID, ok, err)
	}

	// Re-adding "first" deduplicates and preserves Pinned=true.
	dup, err := st.Add(ctx, "first")
	if err != nil {
		t.Fatalf("Add dup: %v", err)
	}
	if dup.ID != e1.ID || !dup.Pinned {
		t.Fatalf("dup = %+v, want ID=%d Pinned=true", dup, e1.ID)
	}

	got := st.Entries()
	if len(got) != 3 || got[0].Text != "first" || got[1].Text != "third" || got[2].Text != "second" {
		t.Fatalf("Entries = %+v", got)
	}

	// Search is case-insensitive.
	found := st.Search("SEC")
	if len(found) != 1 || found[0].ID != e2.ID {
		t.Fatalf("Search(SEC) = %+v", found)
	}

	// Remove "third".
	if removed, err := st.Remove(ctx, e3.ID); err != nil || !removed {
		t.Fatalf("Remove(%d) = %v, %v", e3.ID, removed, err)
	}

	// Clear keeps pinned "first" and removes unpinned "second".
	if err := st.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	afterClear := st.Entries()
	if len(afterClear) != 1 || afterClear[0].ID != e1.ID {
		t.Fatalf("after Clear = %+v, want only pinned first", afterClear)
	}
}

func TestStoreLRUCap(t *testing.T) {
	ctx := context.Background()
	st := NewStore(nil)

	pinned, _ := st.Add(ctx, "keep-me")
	_, _ = st.Pin(ctx, pinned.ID, true)

	for i := 0; i < MaxUnpinned+25; i++ {
		if _, err := st.Add(ctx, fmt.Sprintf("item-%d", i)); err != nil {
			t.Fatalf("Add %d: %v", i, err)
		}
	}

	entries := st.Entries()
	if len(entries) != MaxUnpinned+1 {
		t.Fatalf("len(Entries) = %d, want %d (1 pinned + %d unpinned)", len(entries), MaxUnpinned+1, MaxUnpinned)
	}
	if entries[0].Text != "keep-me" || !entries[0].Pinned {
		t.Fatalf("pinned entry lost: %+v", entries[0])
	}
}

func TestSearchEmoji(t *testing.T) {
	cats := EmojiCategories()
	if len(cats) < 7 {
		t.Fatalf("expected at least 7 categories (All + 6), got %v", cats)
	}
	all := SearchEmoji("", "All")
	if len(all) < 50 {
		t.Fatalf("expected >= 50 emojis, got %d", len(all))
	}
	rockets := SearchEmoji("rocket", "")
	if len(rockets) != 1 || rockets[0].Char != "🚀" {
		t.Fatalf("SearchEmoji(rocket) = %+v", rockets)
	}
	arrows := SearchEmoji("", "Arrows")
	if len(arrows) == 0 {
		t.Fatal("SearchEmoji('', 'Arrows') returned empty")
	}
	for _, em := range arrows {
		if em.Category != "Arrows" {
			t.Errorf("unexpected category %q in Arrows filter", em.Category)
		}
	}
}

func TestProgRegisteredAndCLI(t *testing.T) {
	if _, ok := prog.Lookup("cliphist"); !ok {
		t.Fatal("cliphist program not registered via prog.Register")
	}

	ctx := context.Background()
	st := NewStore(nil)

	var buf bytes.Buffer
	if err := RunWithStore(ctx, st, []string{"add", "hello", "world"}, &buf); err != nil {
		t.Fatalf("cli add: %v", err)
	}
	buf.Reset()
	if err := RunWithStore(ctx, st, []string{"pin", "1"}, &buf); err != nil {
		t.Fatalf("cli pin: %v", err)
	}
	if !strings.Contains(buf.String(), "pinned #1") {
		t.Fatalf("pin output = %q", buf.String())
	}
	buf.Reset()
	if err := RunWithStore(ctx, st, []string{"list", "hello"}, &buf); err != nil {
		t.Fatalf("cli list: %v", err)
	}
	if !strings.Contains(buf.String(), "hello world") {
		t.Fatalf("list output = %q", buf.String())
	}
	buf.Reset()
	if err := RunWithStore(ctx, st, []string{"emoji", "fire"}, &buf); err != nil {
		t.Fatalf("cli emoji: %v", err)
	}
	if !strings.Contains(buf.String(), "🔥") {
		t.Fatalf("emoji output = %q", buf.String())
	}
	buf.Reset()
	if err := RunWithStore(ctx, st, []string{"clear"}, &buf); err != nil {
		t.Fatalf("cli clear: %v", err)
	}
	if err := RunWithStore(ctx, st, []string{"rm", "1"}, &buf); err != nil {
		t.Fatalf("cli rm: %v", err)
	}

	// Cancelled context returns immediately.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunWithStore(cctx, st, []string{"list"}, &bytes.Buffer{}); err != context.Canceled {
		t.Fatalf("cancelled RunWithStore = %v, want context.Canceled", err)
	}
}

func TestGioAppHistoryAndEmoji(t *testing.T) {
	ctx := context.Background()
	st := NewStore(nil)
	_, _ = st.Add(ctx, "alpha")
	_, _ = st.Add(ctx, "beta")

	var copied string
	app := NewGioApp(material.NewTheme(), GioOptions{
		Store:  st,
		OnCopy: func(s string) { copied = s },
	})

	if app.Tab() != TabHistory || len(app.HistoryEntries()) != 2 {
		t.Fatalf("initial state: tab=%v entries=%d", app.Tab(), len(app.HistoryEntries()))
	}

	// Copy selected ("beta", newest first).
	if !app.CopySelected() || copied != "beta" {
		t.Fatalf("CopySelected copied=%q, want beta", copied)
	}

	// Pin selected, then clear unpinned -> only "beta" remains.
	if !app.TogglePinSelected() {
		t.Fatal("TogglePinSelected failed")
	}
	app.ClearUnpinned()
	if len(app.HistoryEntries()) != 1 || app.HistoryEntries()[0].Text != "beta" {
		t.Fatalf("after ClearUnpinned: %+v", app.HistoryEntries())
	}

	// Switch to Emoji tab, search for "rocket", copy it.
	app.SetTab(TabEmoji)
	app.SetEmojiCategory("Nature")
	app.SetQuery("rocket")
	if len(app.EmojiEntries()) != 1 || app.EmojiEntries()[0].Char != "🚀" {
		t.Fatalf("emoji search = %+v", app.EmojiEntries())
	}
	if !app.CopySelected() || copied != "🚀" {
		t.Fatalf("emoji CopySelected copied=%q, want 🚀", copied)
	}
}
