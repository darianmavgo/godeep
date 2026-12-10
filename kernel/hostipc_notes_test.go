package kernel

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"godeep/apps/notes"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/uitree"
	"godeep/pkg/uiview"
)

func notesFixture(t *testing.T) (context.Context, settings.Table[notes.Note], *notesState, *uiview.View) {
	t.Helper()
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	tab := settings.ForPackage[notes.Note](st, notesNS)
	ns := &notesState{}
	v := &uiview.View{Name: "notes", Templates: notesTemplates()}
	return ctx, tab, ns, v
}

func render(t *testing.T, v *uiview.View, ns *notesState, tab settings.Table[notes.Note], now time.Time) (string, *uitree.Node) {
	t.Helper()
	all, err := tab.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	src, tree, err := v.Render("qml", ns.data(all, now))
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	return src, tree
}

func TestNotesView(t *testing.T) {
	ctx, tab, ns, v := notesFixture(t)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)
	in := func(id, event, value string) {
		t.Helper()
		if err := ns.input(ctx, tab, id, event, value, now); err != nil {
			t.Fatal(err)
		}
	}

	// No notes: a new, unsaved one in the editor.
	src, tree := render(t, v, ns, tab, now)
	ids := "," + strings.Join(tree.IDs(), ",") + ","
	for _, id := range []string{"root", "frame_bar", "nav_toggle", "bar_0", "frame_nav", "filter_0", "frame_rows", "frame_status", "status", "b_" + hex.EncodeToString([]byte("new")), "ed_0"} {
		if !strings.Contains(ids, ","+id+",") {
			t.Errorf("no id %s in %s", id, ids)
		}
	}
	if !strings.Contains(src, `"notes/"`) || !strings.Contains(src, `"New note"`) || !strings.Contains(src, `sequence: "Ctrl+N"`) {
		t.Errorf("empty notes view:\n%s", src)
	}

	// Typing makes the note; the next keystroke only patches the list.
	in("ed_0", "change", "Groceries\neggs")
	_, t1 := render(t, v, ns, tab, now)
	in("ed_0", "change", "Groceries\neggs, milk")
	src2, t2 := render(t, v, ns, tab, now)
	ps, full := uitree.Diff(t1, t2, src2)
	if full {
		t.Fatal("a keystroke redrew the whole view")
	}
	for _, p := range ps {
		if strings.HasPrefix(p.ID, "ed_") || strings.HasPrefix(p.ID, "bar_") {
			t.Errorf("a keystroke patched the field being typed in: %+v", p)
		}
	}
	all, _ := tab.All(ctx)
	if len(all) != 1 || all[0].Text != "Groceries\neggs, milk" || all[0].Title() != "Groceries" {
		t.Fatalf("stored %+v", all)
	}
	first := all[0].ID

	// A second note, then pick the first back from the navigator.
	now = now.Add(time.Minute)
	in("b_"+hex.EncodeToString([]byte("new")), "click", "")
	in(fmt.Sprintf("ed_%d", ns.gen), "change", "Trip to Lisbon")
	in("ed_0", "change", "stale") // the old editor's late keystroke is dropped
	all, _ = tab.All(ctx)
	if len(all) != 2 {
		t.Fatalf("%d notes", len(all))
	}
	src, _ = render(t, v, ns, tab, now)
	if !strings.Contains(src, `"Trip to Lisbon"`) || strings.Contains(src, "stale") {
		t.Errorf("after a second note:\n%s", src)
	}
	in("n_"+hex.EncodeToString([]byte(first)), "click", "")
	src, _ = render(t, v, ns, tab, now)
	if !strings.Contains(src, `"notes/`+first+`"`) || !strings.Contains(src, `"Groceries\neggs, milk"`) {
		t.Errorf("after picking the first:\n%s", src)
	}

	// Alt+Down goes to the next row (the older one is below: none).
	in("nav", "prev", "")
	if ns.sel == first {
		t.Error("Alt+Up didn't move to the newer note")
	}

	// A search in the bar, then back.
	in("bar_0", "submit", "lisbon")
	src, _ = render(t, v, ns, tab, now)
	if !strings.Contains(src, `"notes?lisbon"`) || strings.Contains(src, `"Groceries"`) {
		t.Errorf("search view:\n%s", src)
	}
	in("bar_0", "submit", "notes/")

	// Delete asks once, then deletes.
	del := "b_" + hex.EncodeToString([]byte("delete"))
	in(del, "click", "")
	if all, _ = tab.All(ctx); len(all) != 2 {
		t.Fatal("deleted on the first click")
	}
	in(del, "click", "")
	if all, _ = tab.All(ctx); len(all) != 1 {
		t.Fatalf("%d notes after deleting", len(all))
	}

	// The navigator filter narrows rows without touching the field.
	in("filter_0", "change", "zzz")
	src, _ = render(t, v, ns, tab, now)
	if !strings.Contains(src, `"Nothing matches."; visible: true`) || strings.Contains(src, `text: "Groceries"`) {
		t.Errorf("filter didn't narrow:\n%s", src)
	}
	if strings.Contains(src, "zzz") {
		t.Error("the filter's text was rendered back into its field")
	}
}
