//go:build linux && !godeep

package hosted

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"godeep/assets/logo"
)

func TestTrayIconPixmaps(t *testing.T) {
	pix := iconPixmaps(logo.PNG192, 22, 64)
	if len(pix) != 2 {
		t.Fatalf("%d pixmaps, want 2", len(pix))
	}
	for _, p := range pix {
		if len(p.Data) != int(p.W*p.H*4) {
			t.Errorf("%dx%d pixmap has %d bytes", p.W, p.H, len(p.Data))
		}
	}
	if got := dbus.SignatureOf(pix).String(); got != "a(iiay)" {
		t.Errorf("IconPixmap signature %s, want a(iiay)", got)
	}
	if got := dbus.SignatureOf(sniToolTip{}).String(); got != "(sa(iiay)ss)" {
		t.Errorf("ToolTip signature %s, want (sa(iiay)ss)", got)
	}
}

func TestTrayMenuLayout(t *testing.T) {
	m := &dbusMenu{t: &systemTray{}}
	rev, root, derr := m.GetLayout(0, -1, nil)
	if derr != nil {
		t.Fatal(derr)
	}
	if rev == 0 || len(root.Children) != len(trayMenu) {
		t.Fatalf("revision %d, %d children; want >0, %d", rev, len(root.Children), len(trayMenu))
	}
	if got := dbus.SignatureOf(root).String(); got != "(ia{sv}av)" {
		t.Errorf("layout signature %s, want (ia{sv}av)", got)
	}
	first := root.Children[0].Value().(menuLayout)
	if first.Props["label"].Value() != "Open GoDeep" {
		t.Errorf("first item %v", first.Props)
	}
	quit := make(chan struct{})
	m.t.onQuit = func() { close(quit) }
	m.Event(6, "clicked", dbus.MakeVariant(""), 0)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Error("Quit GoDeep did not call onQuit")
	}
}
