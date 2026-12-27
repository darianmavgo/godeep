package sh

import (
	"godeep/apps/deskmode"
	"godeep/kernel/wm"
)

// appMenuExtras defines per-application dynamic menu bar menus injected in
// macOS mode right before Window and Help.
func appMenuExtras(app string) []deskmode.Menu {
	switch app {
	case "Gomium":
		return []deskmode.Menu{
			{
				ID:    "app_history",
				Label: "History",
				Items: []deskmode.Item{
					{Label: "Back", Action: "key:SUPER + LEFT"},
					{Label: "Forward", Action: "key:SUPER + RIGHT"},
					{Rule: true},
					{Label: "Reload Page", Action: "key:SUPER + R"},
				},
			},
			{
				ID:    "app_bookmarks",
				Label: "Tabs",
				Items: []deskmode.Item{
					{Label: "New Tab", Action: "key:SUPER + T"},
					{Label: "Close Tab", Action: "key:SUPER + W"},
					{Label: "Open Location…", Action: "key:SUPER + L"},
				},
			},
		}
	case "Files":
		return []deskmode.Menu{
			{
				ID:    "app_folder",
				Label: "Folder",
				Items: []deskmode.Item{
					{Label: "New Folder", Action: "key:SUPER + SHIFT + N"},
					{Label: "Go Up", Action: "key:SUPER + UP"},
					{Label: "Back", Action: "key:SUPER + LEFTBRACKET"},
					{Rule: true},
					{Label: "Quick Look", Action: "key:SPACE"},
					{Label: "Move to Trash", Action: "key:SUPER + BACKSPACE"},
				},
			},
		}
	case "Edit":
		return []deskmode.Menu{
			{
				ID:    "app_find",
				Label: "Find",
				Items: []deskmode.Item{
					{Label: "Find…", Action: "key:SUPER + F"},
					{Label: "Save", Action: "key:SUPER + S"},
					{Label: "Select All", Action: "key:SUPER + A"},
				},
			},
		}
	case "Terminal":
		return []deskmode.Menu{
			{
				ID:    "app_shell",
				Label: "Shell",
				Items: []deskmode.Item{
					{Label: "New Terminal", Action: "new_terminal"},
					{Rule: true},
					{Label: "Clear Screen", Action: "key:CTRL + L"},
					{Label: "Interrupt (^C)", Action: "key:CTRL + C"},
					{Rule: true},
					{Label: "Activity Monitor", Action: "activity"},
				},
			},
		}
	case "Activity Monitor":
		return []deskmode.Menu{
			{
				ID:    "app_monitor",
				Label: "Monitor",
				Items: []deskmode.Item{
					{Label: "Force Quit…", Action: "force_quit"},
					{Label: "New Terminal", Action: "new_terminal"},
				},
			},
		}
	}
	return nil
}

// barMenusForApp returns the menu bar titles for mode and the focused app,
// splicing per-app menus right before "window" / "help" in macOS mode.
func barMenusForApp(mode *deskmode.Mode, app string) []wm.BarMenu {
	if mode == nil {
		return nil
	}
	extras := []deskmode.Menu(nil)
	if mode.Name == "macos" {
		extras = appMenuExtras(app)
	}
	var out []wm.BarMenu
	inserted := false
	for _, u := range mode.Menus {
		if u.Label == "" {
			continue
		}
		if !inserted && len(extras) > 0 && (u.ID == "window" || u.ID == "help") {
			for _, ex := range extras {
				out = append(out, wm.BarMenu{ID: ex.ID, Label: ex.Label})
			}
			inserted = true
		}
		out = append(out, wm.BarMenu{ID: u.ID, Label: u.Label})
	}
	if !inserted {
		for _, ex := range extras {
			out = append(out, wm.BarMenu{ID: ex.ID, Label: ex.Label})
		}
	}
	return out
}

// menuByIDForApp finds a menu either in the mode or in app's dynamic extras.
func menuByIDForApp(mode *deskmode.Mode, app, id string) *deskmode.Menu {
	if mode == nil {
		return nil
	}
	if mode.Name == "macos" {
		for _, ex := range appMenuExtras(app) {
			if ex.ID == id {
				cp := ex
				return &cp
			}
		}
	}
	return mode.Menu(id)
}

// helpSearchItems gathers every clickable item from all menus in the active
// bar (mode + app extras), prefixed with its menu name ("Window ▸ Left Half").
func helpSearchItems(mode *deskmode.Mode, app string) []menuItem {
	if mode == nil {
		return nil
	}
	var menus []deskmode.Menu
	for _, u := range mode.Menus {
		if u.Label != "" && u.ID != "help" {
			menus = append(menus, u)
		}
	}
	if mode.Name == "macos" {
		menus = append(menus, appMenuExtras(app)...)
	}
	var out []menuItem
	for _, u := range menus {
		for _, it := range u.Items {
			if it.Rule || it.Action == "" || it.List != "" {
				continue
			}
			label := u.Label + " ▸ " + it.Label
			out = append(out, menuItem{
				Item: deskmode.Item{Label: label, Action: it.Action},
				key:  mode.Shortcut(it.Action),
			})
		}
	}
	return out
}
