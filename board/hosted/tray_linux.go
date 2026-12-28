//go:build linux && !godeep

package hosted

// The Linux tray icon is a StatusNotifierItem (the freedesktop/KDE tray
// protocol over D-Bus) with a com.canonical.dbusmenu menu. On Omarchy the
// bar (quickshell) is the StatusNotifierWatcher and shows it; any
// SNI-capable bar (waybar, KDE, GNOME with the AppIndicator extension) does
// too. The menu mirrors godeep.exe's Windows tray menu.

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
	"golang.org/x/image/draw"

	"godeep/assets/logo"
	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/hostipc"
)

const (
	sniPath        = dbus.ObjectPath("/StatusNotifierItem")
	sniIface       = "org.kde.StatusNotifierItem"
	menuPath       = dbus.ObjectPath("/MenuBar")
	menuIface      = "com.canonical.dbusmenu"
	watcherName    = "org.kde.StatusNotifierWatcher"
	watcherPath    = dbus.ObjectPath("/StatusNotifierWatcher")
	trayTitle      = "GoDeep"
	trayTooltipSub = "running in the background"
)

// trayItem is one entry of the tray menu. page is the UI page it opens;
// quit marks "Quit GoDeep"; an empty label is a separator.
type trayItem struct {
	id    int32
	label string
	page  string
	quit  bool
}

var trayMenu = []trayItem{
	{id: 1, label: "Open GoDeep", page: "hub"},
	{id: 2, label: "Open Shell", page: "shell"},
	{id: 8, label: "Files", page: "files"},
	{id: 3, label: "Processes", page: "procs"},
	{id: 9, label: "Devices", page: "devices"},
	{id: 4, label: "Kernel Log", page: "logs"},
	{id: 7, label: "Block or Allow a Site…", page: "focus"},
	{id: 5},
	{id: 6, label: "Quit GoDeep", quit: true},
}

type systemTray struct {
	hub    *hostipc.UIHub
	onQuit func()
	conn   *dbus.Conn
	name   string
	stop   sync.Once
}

// startSystemTray puts godeep's icon in the desktop's tray. Without a
// session bus or a tray host it logs why and returns a tray that does
// nothing: the daemon is still reachable over its control socket.
func startSystemTray(hub *hostipc.UIHub, onQuit func()) *systemTray {
	t := &systemTray{hub: hub, onQuit: onQuit}
	if err := t.start(); err != nil {
		fmt.Fprintln(os.Stderr, "godeep: tray:", err)
		if t.conn != nil {
			t.conn.Close()
			t.conn = nil
		}
	}
	return t
}

func (t *systemTray) start() error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("session bus: %w", err)
	}
	t.conn = conn

	sni := &sniObject{t: t}
	if err := conn.Export(sni, sniPath, sniIface); err != nil {
		return err
	}
	pixmaps := iconPixmaps(logo.PNG192, 22, 32, 48, 64)
	sniProps, err := prop.Export(conn, sniPath, prop.Map{sniIface: {
		"Category":   {Value: "ApplicationStatus"},
		"Id":         {Value: "godeep"},
		"Title":      {Value: trayTitle},
		"Status":     {Value: "Active"},
		"WindowId":   {Value: int32(0)},
		"IconName":   {Value: ""},
		"IconPixmap": {Value: pixmaps},
		"ToolTip": {Value: sniToolTip{
			Title: trayTitle,
			Body:  fmt.Sprintf("%s (pid %d)", trayTooltipSub, os.Getpid()),
			Icon:  pixmaps,
		}},
		"ItemIsMenu": {Value: false},
		"Menu":       {Value: menuPath},
	}})
	if err != nil {
		return err
	}
	if err := conn.Export(introspect.NewIntrospectable(&introspect.Node{
		Name: string(sniPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: sniIface, Methods: introspect.Methods(sni), Properties: sniProps.Introspection(sniIface)},
		},
	}), sniPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	menu := &dbusMenu{t: t}
	if err := conn.Export(menu, menuPath, menuIface); err != nil {
		return err
	}
	menuProps, err := prop.Export(conn, menuPath, prop.Map{menuIface: {
		"Version":       {Value: uint32(3)},
		"TextDirection": {Value: "ltr"},
		"Status":        {Value: "normal"},
		"IconThemePath": {Value: []string{}},
	}})
	if err != nil {
		return err
	}
	if err := conn.Export(introspect.NewIntrospectable(&introspect.Node{
		Name: string(menuPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: menuIface, Methods: introspect.Methods(menu), Properties: menuProps.Introspection(menuIface)},
		},
	}), menuPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	// The spec's well-known name for an item: org.kde.StatusNotifierItem-PID-ID.
	t.name = fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	if _, err := conn.RequestName(t.name, dbus.NameFlagDoNotQueue); err != nil {
		return fmt.Errorf("request %s: %w", t.name, err)
	}

	// Re-register whenever a watcher appears: the bar restarting (or
	// starting after godeep) would otherwise lose the icon for good.
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherName),
	); err != nil {
		return err
	}
	sigs := make(chan *dbus.Signal, 8)
	conn.Signal(sigs)
	proc.Kthread("tray-watcher", func() {
		for s := range sigs {
			if s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) == 3 {
				if newOwner, _ := s.Body[2].(string); newOwner != "" {
					t.register()
				}
			}
		}
	})
	t.register()
	return nil
}

func (t *systemTray) register() {
	call := t.conn.Object(watcherName, watcherPath).Call(watcherName+".RegisterStatusNotifierItem", 0, t.name)
	if call.Err != nil {
		fmt.Fprintf(os.Stderr, "godeep: tray: no tray host yet (%v); the icon appears when one starts\n", call.Err)
	}
}

// Stop removes the icon.
func (t *systemTray) Stop() {
	t.stop.Do(func() {
		if t.conn != nil {
			t.conn.Close() // releases the name: the watcher drops the item
		}
	})
}

// D-Bus calls arrive on godbus's dispatch goroutine; answer them at once and
// do the work in a kernel thread.
func (t *systemTray) open(page string) {
	proc.Kthread("tray-open", func() { openOrActivateUI(t.hub, page) })
}

func (t *systemTray) quit() {
	if t.onQuit != nil {
		proc.Kthread("tray-quit", t.onQuit)
	}
}

// sniObject carries org.kde.StatusNotifierItem's methods.
type sniObject struct{ t *systemTray }

func (s *sniObject) Activate(x, y int32) *dbus.Error {
	s.t.open("hub")
	return nil
}

func (s *sniObject) SecondaryActivate(x, y int32) *dbus.Error {
	s.t.open("shell")
	return nil
}

// ContextMenu is only called by hosts that can't show the dbusmenu.
func (s *sniObject) ContextMenu(x, y int32) *dbus.Error {
	s.t.open("hub")
	return nil
}

func (s *sniObject) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// sniPixmap is one IconPixmap entry, (iiay): ARGB32 in network byte order.
type sniPixmap struct {
	W, H int32
	Data []byte
}

// sniToolTip is (sa(iiay)ss): icon name, icon pixmaps, title, body.
type sniToolTip struct {
	IconName string
	Icon     []sniPixmap
	Title    string
	Body     string
}

// iconPixmaps scales the PNG logo to each size. A logo that won't decode
// leaves the item without a pixmap (the host shows a placeholder) rather
// than failing the daemon.
func iconPixmaps(pngData []byte, sizes ...int) []sniPixmap {
	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		fmt.Fprintln(os.Stderr, "godeep: tray: logo:", err)
		return []sniPixmap{}
	}
	out := make([]sniPixmap, 0, len(sizes))
	for _, n := range sizes {
		dst := image.NewNRGBA(image.Rect(0, 0, n, n))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		data := make([]byte, 0, n*n*4)
		for i := 0; i < len(dst.Pix); i += 4 {
			r, g, b, a := dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3]
			data = append(data, a, r, g, b)
		}
		out = append(out, sniPixmap{W: int32(n), H: int32(n), Data: data})
	}
	return out
}

// dbusMenu serves com.canonical.dbusmenu: a fixed one-level menu, so the
// layout revision never changes and no LayoutUpdated signal is needed.
type dbusMenu struct{ t *systemTray }

// menuLayout is (ia{sv}av): id, properties, children (each a variant of
// the same struct).
type menuLayout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type menuItemProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

func itemProps(it trayItem) map[string]dbus.Variant {
	if it.label == "" {
		return map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}
	}
	return map[string]dbus.Variant{
		"label":   dbus.MakeVariant(it.label),
		"enabled": dbus.MakeVariant(true),
		"visible": dbus.MakeVariant(true),
	}
}

func (m *dbusMenu) GetLayout(parentID, depth int32, names []string) (uint32, menuLayout, *dbus.Error) {
	if parentID != 0 {
		for _, it := range trayMenu {
			if it.id == parentID {
				return 1, menuLayout{ID: it.id, Props: itemProps(it), Children: []dbus.Variant{}}, nil
			}
		}
		return 0, menuLayout{}, dbus.MakeFailedError(fmt.Errorf("no menu item %d", parentID))
	}
	root := menuLayout{
		ID:       0,
		Props:    map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")},
		Children: []dbus.Variant{},
	}
	if depth != 0 {
		for _, it := range trayMenu {
			root.Children = append(root.Children, dbus.MakeVariant(menuLayout{ID: it.id, Props: itemProps(it), Children: []dbus.Variant{}}))
		}
	}
	return 1, root, nil
}

func (m *dbusMenu) GetGroupProperties(ids []int32, names []string) ([]menuItemProps, *dbus.Error) {
	out := []menuItemProps{}
	for _, it := range trayMenu {
		for _, id := range ids {
			if id == it.id {
				out = append(out, menuItemProps{ID: it.id, Props: itemProps(it)})
			}
		}
	}
	return out, nil
}

func (m *dbusMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	for _, it := range trayMenu {
		if it.id == id {
			if v, ok := itemProps(it)[name]; ok {
				return v, nil
			}
		}
	}
	return dbus.MakeVariant(""), dbus.MakeFailedError(fmt.Errorf("no property %q on item %d", name, id))
}

func (m *dbusMenu) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	for _, it := range trayMenu {
		if it.id != id {
			continue
		}
		switch {
		case it.quit:
			m.t.quit()
		case it.page != "":
			m.t.open(it.page)
		}
	}
	return nil
}

func (m *dbusMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		m.Event(e.ID, e.EventID, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}

func (m *dbusMenu) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (m *dbusMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}
