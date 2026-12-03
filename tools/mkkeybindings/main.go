// Command mkkeybindings creates assets/keybindings.sqlite with columns per
// environment (mac_native, win11_hosted) and one row per UI behavior.
package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/ncruces/go-sqlite3/driver"
)

type binding struct {
	action      string
	category    string
	behavior    string
	macNative   string
	win11Hosted string
	win11Notes  string
}

var bindings = []binding{
	// Window management
	{"new", "window", "Open new terminal window", "Cmd+Return / Cmd+N", "Alt+Return / Alt+N", "Win+N opens Notification Center"},
	{"close", "window", "Close focused window", "Cmd+W", "Alt+W", "Win+W opens Widgets"},
	{"close_all", "window", "Close all windows", "Opt+Cmd+W", "Ctrl+Alt+W", "Avoids Win+W"},
	{"cycle_next", "window", "Cycle focus to next window", "Cmd+` / Cmd+Tab", "Alt+`", "Alt+Tab is Windows task switcher"},
	{"cycle_prev", "window", "Cycle focus to previous window", "Shift+Cmd+` / Shift+Cmd+Tab", "Alt+Shift+`", "Alt+Shift+Tab is Windows task switcher"},
	{"minimize", "window", "Minimize focused window", "Cmd+M", "Alt+M", "Win+M minimizes all Windows apps"},
	{"restore_all", "window", "Restore all minimized windows", "Shift+Cmd+M", "Alt+Shift+M", "Win+Shift+M restores Windows apps"},
	{"hide", "window", "Hide focused window", "Cmd+H", "Alt+H", "Win+H opens Voice Typing"},
	{"hide_others", "window", "Hide all other windows", "Opt+Cmd+H", "Ctrl+Alt+H", "Avoids Win+H"},

	// Tiling & layout
	{"focus_left", "layout", "Move focus left", "Super+Left", "Alt+Left", "Win+Left snaps Windows window"},
	{"focus_right", "layout", "Move focus right", "Super+Right", "Alt+Right", "Win+Right snaps Windows window"},
	{"focus_up", "layout", "Move focus up", "Super+Up", "Alt+Up", "Win+Up maximizes Windows window"},
	{"focus_down", "layout", "Move focus down", "Super+Down", "Alt+Down", "Win+Down minimizes Windows window"},
	{"swap_left", "layout", "Swap window left", "Super+Shift+Left", "Alt+Shift+Left", "Win+Shift+Left moves across monitors"},
	{"swap_right", "layout", "Swap window right", "Super+Shift+Right", "Alt+Shift+Right", "Win+Shift+Right moves across monitors"},
	{"swap_up", "layout", "Swap window up", "Super+Shift+Up", "Alt+Shift+Up", "Win+Shift+Up stretches vertically"},
	{"swap_down", "layout", "Swap window down", "Super+Shift+Down", "Alt+Shift+Down", "Win+Shift+Down restores vertically"},
	{"tile_left", "layout", "Tile window left half", "Ctrl+Cmd+Left", "Ctrl+Alt+Left", "Win+Ctrl+Left switches Windows desktop"},
	{"tile_right", "layout", "Tile window right half", "Ctrl+Cmd+Right", "Ctrl+Alt+Right", "Win+Ctrl+Right switches Windows desktop"},
	{"tile_top", "layout", "Tile window top / maximize", "Ctrl+Cmd+Up / Ctrl+Cmd+F", "Ctrl+Alt+Up", "Avoids Win+Ctrl+Up"},
	{"tile_restore", "layout", "Restore tiled window", "Ctrl+Cmd+Down", "Ctrl+Alt+Down", "Avoids Win+Ctrl+Down"},
	{"tile_center", "layout", "Center floating window", "Ctrl+Cmd+C", "Ctrl+Alt+C", "Win+Ctrl+C toggles color filters"},
	{"float", "layout", "Toggle floating / tiled", "Super+T", "Alt+T", "Win+T cycles taskbar"},
	{"sticky", "layout", "Toggle sticky pop-out across workspaces", "Super+O", "Alt+O", "Win+O locks screen orientation"},
	{"split", "layout", "Toggle horizontal / vertical split", "Super+J", "Alt+J", "Avoids Win+J"},
	{"gaps", "layout", "Toggle window gaps on / off", "Super+G", "Alt+G", "Win+G opens Xbox Game Bar"},
	{"fullscreen", "layout", "Toggle true fullscreen", "Super+F", "Alt+F", "Win+F opens Feedback Hub"},
	{"workspace_max", "layout", "Toggle workspace maximize", "Super+Alt+F", "Ctrl+Alt+F", "Avoids Win+F"},
	{"ratio_grow", "layout", "Grow master split ratio", "Super+=", "Alt+=", "Win+= opens Magnifier"},
	{"ratio_shrink", "layout", "Shrink master split ratio", "Super+-", "Alt+-", "Win+- zooms out Magnifier"},

	// Workspaces
	{"ws_switch", "workspace", "Switch to workspace 1..10", "Super+1..0", "Alt+1..0", "Win+1..0 launches taskbar apps"},
	{"ws_move_follow", "workspace", "Move window to workspace 1..10 (+follow)", "Super+Shift+1..0", "Alt+Shift+1..0", "Win+Shift+1..0 opens new taskbar instance"},
	{"ws_move_nofollow", "workspace", "Move window to workspace 1..10 (no follow)", "Super+Shift+Alt+1..0", "Ctrl+Alt+Shift+1..0", "Avoids Win+Shift+1..0"},

	// Overlays & menus
	{"menu", "overlay", "Toggle Mavgo quick menu", "Super+Space / Super+Esc / F4 / Super tap", "Ctrl+Alt+Space / F4", "Win+Space switches input language; Alt+Space opens Windows system menu"},
	{"help", "overlay", "Toggle keybindings cheat sheet", "Super+K / F3", "Alt+K / F3", "Win+K opens Cast"},
	{"esc", "overlay", "Close active overlay", "Esc", "Esc", "No conflict"},

	// Clipboard
	{"copy", "clipboard", "Copy focused terminal to host clipboard", "Cmd+C", "Ctrl+Shift+C", "Ctrl+C is terminal SIGINT; matches Windows Terminal"},
	{"paste", "clipboard", "Paste host clipboard into focused terminal", "Cmd+V", "Ctrl+Shift+V", "Win+V opens Windows clipboard history; matches Windows Terminal"},

	// System / power
	{"quit_ask", "system", "Open quit / power dialog", "Cmd+Q", "Alt+Q", "Win+Q opens Windows Search"},
	{"quit", "system", "Quit desktop immediately to console", "Shift+Cmd+Q / Opt+Cmd+Esc", "Alt+Shift+Q", "Avoids Win+Q and Alt+F4"},
	{"halt", "system", "Shut down godeep immediately", "Ctrl+Opt+Cmd+Q", "Ctrl+Alt+Q", "Avoids Win+Ctrl+Alt+Q"},
}

func main() {
	outPath := filepath.Join("assets", "keybindings.sqlite")
	if len(os.Args) > 1 {
		outPath = os.Args[1]
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Remove(outPath)

	db, err := sql.Open("sqlite3", outPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer db.Close()

	_, err = db.Exec(`
CREATE TABLE keybindings (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	action       TEXT NOT NULL UNIQUE,
	category     TEXT NOT NULL,
	behavior     TEXT NOT NULL,
	mac_native   TEXT NOT NULL,
	win11_hosted TEXT NOT NULL,
	win11_notes  TEXT NOT NULL
);`)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	stmt, err := db.Prepare(`INSERT INTO keybindings (action, category, behavior, mac_native, win11_hosted, win11_notes) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer stmt.Close()

	for _, b := range bindings {
		if _, err := stmt.Exec(b.action, b.category, b.behavior, b.macNative, b.win11Hosted, b.win11Notes); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM keybindings`).Scan(&n); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d keybindings to %s\n", n, outPath)
}
