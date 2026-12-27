package sh

import (
	"image"

	"godeep/apps/deskmode"
	"godeep/kernel/wm"
)

// Right-click menus, as on a Mac: the right button (or a two-finger click)
// opens a menu at the pointer with what can be done to what is under it.
// The empty desktop and a window's title bar are the desktop's (the
// compositor's RightClick); a terminal's are the desktop's too. A Gio app
// with a ContextMenus method makes its own with dk.popup; any other gets
// the Edit menu, whose items press the keys it already knows.

func menuOf(label, action string) menuItem {
	return menuItem{Item: deskmode.Item{Label: label, Action: action}}
}

func menuRule() menuItem { return menuItem{Item: deskmode.Item{Rule: true}} }

// act does what a chosen item says: its menu's own run, or a desktop action.
func (m *openMenu) act(dk *desktop, do string) {
	if m.run != nil {
		m.run(do)
		return
	}
	dk.do(do)
}

// popupAt opens a menu anchored at p (screen pixels).
func (dk *desktop) popupAt(p image.Point, title string, items []menuItem, run func(action string)) {
	m := &openMenu{id: "popup", here: true, at: p, run: run, levels: []menuLevel{{title: title, items: items, sel: -1}}}
	select {
	case dk.acts <- desktopAction{kind: "popup", menu: m}:
	default:
	}
}

// zoomMenuItems returns the Sequoia-style green-button hover/right-click menu.
func zoomMenuItems() []menuItem {
	return []menuItem{
		menuOf("Fill", "tile_top"),
		menuOf("Center", "tile_center"),
		menuRule(),
		menuOf("Left Half", "tile_left"),
		menuOf("Right Half", "tile_right"),
		menuOf("Top Half", "tile_top_half"),
		menuOf("Bottom Half", "tile_bottom_half"),
		menuRule(),
		menuOf("Top Left", "tile_top_left"),
		menuOf("Top Right", "tile_top_right"),
		menuOf("Bottom Left", "tile_bottom_left"),
		menuOf("Bottom Right", "tile_bottom_right"),
		menuOf("Return to Previous Size", "tile_restore"),
		menuRule(),
		menuOf("Enter Full Screen", "fullscreen"),
		menuOf("Zoom", "maximize"),
	}
}

// popup opens a menu at the pointer. run, if set, gets the chosen item's
// action instead of the desktop, on the desktop's goroutine: it must not
// wait. Safe from any goroutine; it never waits either.
func (dk *desktop) popup(title string, items []menuItem, run func(action string)) {
	m := &openMenu{id: "popup", here: true, run: run, levels: []menuLevel{{title: title, items: items, sel: -1}}}
	select {
	case dk.acts <- desktopAction{kind: "popup", menu: m}:
	default:
	}
}

// rightClick is the compositor's RightClick: the empty desktop (w nil) or a
// title bar. The window is already in front with the keyboard, so the
// window actions act on it.
func (dk *desktop) rightClick(w *wm.Window, _ image.Point) bool {
	if w == nil {
		dk.popup("Desktop", desktopMenu, nil)
	} else {
		dk.popup(w.TitleNow(), windowMenu, nil)
	}
	return true
}

var desktopMenu = []menuItem{
	menuOf("New Terminal", "new"),
	menuOf("Open Gomium", "app:Gomium"),
	menuOf("Open Files", "files"),
	menuOf("Open Editor", "app:Edit"),
	menuRule(),
	menuOf("Mission Control", "mission"),
	menuOf("Screenshot…", "screenshot_menu"),
	menuRule(),
	menuOf("Change Wallpaper…", "settings:appearance"),
	menuOf("Displays…", "settings:displays"),
	menuOf("Settings…", "settings"),
}

var windowMenu = []menuItem{
	menuOf("Copy", "copy"),
	menuOf("Paste", "paste"),
	menuRule(),
	menuOf("Toggle Fullscreen", "fullscreen"),
	menuOf("Minimize", "minimize"),
	menuRule(),
	menuOf("Tile Left", "tile_left"),
	menuOf("Tile Right", "tile_right"),
	menuOf("Float", "float"),
	menuRule(),
	menuOf("Close Window", "close"),
}

var terminalMenu = []menuItem{
	menuOf("Copy", "copy"),
	menuOf("Paste", "paste"),
	menuRule(),
	menuOf("New Terminal", "new"),
	menuOf("Toggle Fullscreen", "fullscreen"),
	menuRule(),
	menuOf("Close Window", "close"),
}

// editMenu is for a Gio app without menus of its own: its items press the
// keys every Gio text field knows.
var editMenu = []menuItem{
	menuOf("Cut", "Cmd+X"),
	menuOf("Copy", "Cmd+C"),
	menuOf("Paste", "Cmd+V"),
	menuOf("Select All", "Cmd+A"),
	menuRule(),
	menuOf("Full Screen", "fullscreen"),
	menuOf("Close", "close"),
}

// editRun is what the Edit menu's items do: a key press, or a window action.
func (dk *desktop) editRun(action string) {
	if a, ok := plainActions[action]; ok { // not dk.do: menuApps would refer to itself
		select {
		case dk.acts <- a:
		default:
		}
		return
	}
	dk.press(action)
}
