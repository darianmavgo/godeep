// Package deskmode holds the desktop's modes: which bar, menus, keys and
// window layout it has. A mode is a row in godeep.db (desktop.modes), first
// written from the image (modes/*.json) and then the person's to change;
// desktop.prefs mode names the one in use. docs/os/Modes.md.
package deskmode

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"godeep/apps/keybind"
)

//go:embed modes/*.json
var files embed.FS

// Names are the built-in modes, the default first.
var Names = []string{"macos", "omarchy"}

// Default is the mode of a desktop nobody chose one for.
const Default = "macos"

// Mode is how the desktop is organized.
type Mode struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Bar         string `json:"bar"`               // UI document (docs/os/GDL.md)
	Profile     string `json:"profile"`           // keybinding profile switched to with the mode
	Keycaps     string `json:"keycaps,omitempty"` // how menus write a shortcut: symbols (⇧⌘3) or words (Super+Shift+3)
	Windows     string `json:"windows"`           // float or tile
	TitleHeight int    `json:"title_height"`      // dp; 0: no title bars
	Buttons     string `json:"buttons"`           // in the title bar: left (close, minimize, zoom), right (close) or none
	Menus       []Menu `json:"menus"`
	Keys        []Key  `json:"keys"`
}

// Menu is a menu. One with a Label is listed in the bar; a bar document can
// name any of them ("menu ID").
type Menu struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Title string `json:"title,omitempty"` // shown above it when it is centered
	Items []Item `json:"items"`
}

// Item is a line of a menu: an action, a menu of its own (Items), a list the
// desktop fills in (List) or a line between groups (Rule).
type Item struct {
	Icon   string `json:"icon,omitempty"`
	Label  string `json:"label,omitempty"` // {app}: the app in front
	Action string `json:"action,omitempty"`
	Items  []Item `json:"items,omitempty"`
	List   string `json:"list,omitempty"`   // apps, windows, styles or modes
	Inline bool   `json:"inline,omitempty"` // the list's lines go here, not in a menu of their own
	Rule   bool   `json:"rule,omitempty"`
}

// Key binds a key combination to an action. "1..0" as the key is the ten
// digits, and N in the action the number (0 is 10).
type Key struct {
	Group  string `json:"group,omitempty"`
	Combo  string `json:"combo"`
	Action string `json:"action"`
	Label  string `json:"label,omitempty"`
}

// Lists the desktop fills in.
var Lists = []string{"apps", "windows", "styles", "modes"}

const digits = "1..0"

// Builtin is a mode as the image has it.
func Builtin(name string) (Mode, error) {
	b, err := files.ReadFile("modes/" + name + ".json")
	if err != nil {
		return Mode{}, fmt.Errorf("no desktop mode %q (there are %s)", name, strings.Join(Names, " and "))
	}
	var m Mode
	if err := json.Unmarshal(b, &m); err != nil {
		return Mode{}, fmt.Errorf("mode %s: %w", name, err)
	}
	return m, m.Check()
}

// Check reports the first thing wrong with m.
func (m *Mode) Check() error {
	bad := func(f string, a ...any) error { return fmt.Errorf("mode %s: "+f, append([]any{m.Name}, a...)...) }
	switch {
	case m.Name == "" || m.Label == "" || m.Bar == "" || m.Profile == "":
		return bad("name, label, bar and profile are needed")
	case m.Windows != "float" && m.Windows != "tile":
		return bad("windows is float or tile, not %q", m.Windows)
	case m.Buttons != "left" && m.Buttons != "right" && m.Buttons != "none":
		return bad("buttons is left, right or none, not %q", m.Buttons)
	case m.Keycaps != "" && m.Keycaps != "symbols" && m.Keycaps != "words":
		return bad("keycaps is symbols or words, not %q", m.Keycaps)
	case m.TitleHeight < 0 || m.TitleHeight > 60:
		return bad("title_height is 0 to 60")
	case m.Windows == "float" && m.TitleHeight == 0:
		return bad("floating windows need a title bar to move them by (title_height)")
	}
	seen := map[string]bool{}
	for _, u := range m.Menus {
		if u.ID == "" || seen[u.ID] || strings.ContainsAny(u.ID, " \t") {
			return bad("menu id %q is missing, used twice or has a space", u.ID)
		}
		seen[u.ID] = true
		if err := checkItems(u.Items, 0); err != nil {
			return bad("menu %s: %v", u.ID, err)
		}
	}
	for _, k := range m.Keys {
		if k.Action == "" {
			return bad("%s has no action", k.Combo)
		}
		for _, c := range k.expand() {
			if _, err := keybind.ParseCombo(c.Combo); err != nil {
				return bad("%s: %v", k.Combo, err)
			}
		}
	}
	return nil
}

func checkItems(items []Item, depth int) error {
	if depth > 5 {
		return errors.New("menus more than 5 deep")
	}
	for _, it := range items {
		n := 0
		for _, has := range []bool{it.Rule, it.Action != "", len(it.Items) > 0, it.List != ""} {
			if has {
				n++
			}
		}
		if n != 1 {
			return fmt.Errorf("item %q needs one of action, items, list and rule", it.Label)
		}
		if !it.Rule && it.Label == "" {
			return fmt.Errorf("item for %q has no label", it.Action+it.List)
		}
		known := it.List == ""
		for _, l := range Lists {
			known = known || l == it.List
		}
		if !known {
			return fmt.Errorf("item %q: no list %q (there are %s)", it.Label, it.List, strings.Join(Lists, ", "))
		}
		if err := checkItems(it.Items, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// expand writes out a digits key.
func (k Key) expand() []Key {
	pre, ok := strings.CutSuffix(k.Combo, digits)
	if !ok {
		return []Key{k}
	}
	out := make([]Key, 10)
	for i := range out {
		out[i] = k
		out[i].Combo = pre + strconv.Itoa((i+1)%10)
		out[i].Action = strings.TrimSuffix(k.Action, "N") + strconv.Itoa(i+1)
	}
	return out
}

// AllKeys are the keys with digit ranges written out.
func (m *Mode) AllKeys() []Key {
	var out []Key
	for _, k := range m.Keys {
		out = append(out, k.expand()...)
	}
	return out
}

// Menu is the menu called id, or nil.
func (m *Mode) Menu(id string) *Menu {
	for i := range m.Menus {
		if m.Menus[i].ID == id {
			return &m.Menus[i]
		}
	}
	return nil
}

// Shortcut is how a menu shows the key for action, "" if it has none.
func (m *Mode) Shortcut(action string) string {
	if c, ok := strings.CutPrefix(action, "key:"); ok {
		return m.Keycap(c)
	}
	for _, k := range m.Keys {
		if k.Action == action {
			return m.Keycap(k.Combo)
		}
	}
	return ""
}

var symbols = map[string]string{"RETURN": "↩", "ESCAPE": "⎋", "BACKSPACE": "⌫", "DELETE": "⌦", "TAB": "⇥",
	"LEFT": "←", "RIGHT": "→", "UP": "↑", "DOWN": "↓", "SPACE": "Space",
	"COMMA": ",", "PERIOD": ".", "SLASH": "/", "MINUS": "-", "EQUAL": "=", "GRAVE": "`", "BRACKETLEFT": "[", "BRACKETRIGHT": "]"}

// Keycap writes a combination the mode's way: ⇧⌘3 or Super+Shift+3.
func (m *Mode) Keycap(combo string) string {
	var mods = map[string]bool{}
	key := ""
	for _, p := range strings.Split(combo, "+") {
		p = strings.ToUpper(strings.TrimSpace(p))
		switch p {
		case "SUPER", "CTRL", "ALT", "SHIFT":
			mods[p] = true
		default:
			key = p
		}
	}
	if m.Keycaps == "symbols" {
		s := ""
		for _, x := range [][2]string{{"CTRL", "⌃"}, {"ALT", "⌥"}, {"SHIFT", "⇧"}, {"SUPER", "⌘"}} { // macOS's order
			if mods[x[0]] {
				s += x[1]
			}
		}
		if c, ok := symbols[key]; ok {
			key = c
		}
		return s + key
	}
	var out []string
	for _, x := range [][2]string{{"SUPER", "Super"}, {"SHIFT", "Shift"}, {"CTRL", "Ctrl"}, {"ALT", "Alt"}} {
		if mods[x[0]] {
			out = append(out, x[1])
		}
	}
	if len(key) > 1 && key != digits && !(key[0] == 'F' && key[1] <= '9') {
		if c, ok := symbols[key]; ok && len(c) == 1 {
			key = c
		} else {
			key = key[:1] + strings.ToLower(key[1:])
		}
	}
	return strings.Join(append(out, key), "+")
}
