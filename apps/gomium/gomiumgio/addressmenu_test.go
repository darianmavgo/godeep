package gomiumgio

import (
	"testing"

	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The desktop leaves the right button to the browser, whose address field has a
// menu of its own.
func TestAddressMenu(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	if _, ok := any(r.win).(interface{ ContextMenus() }); !ok {
		t.Error("the desktop would open its own menu")
	}
	w := r.win.tab()
	at := w.omni.rect.Min
	r.mouse(float32(at.X+60), float32(at.Y+int(stripH)+10), pointer.ButtonSecondary)
	if len(r.win.menu.items) != 5 {
		t.Fatalf("menu: %v", r.win.menu.items)
	}
	if got := w.bar.SelectedText(); got != srv.URL+"/a" {
		t.Errorf("marked: %q", got)
	}
	if p := r.win.menu.at; p.X != at.X+60 || p.Y != at.Y+int(stripH)+10 {
		t.Errorf("the menu is at %v", p)
	}
	r.win.menu.clicks[3].Click() // Delete
	r.run()
	if w.bar.Len() != 0 || !w.typed || len(r.win.menu.items) != 0 {
		t.Errorf("after Delete: %q, menu %v", w.bar.Text(), r.win.menu.items)
	}
}
