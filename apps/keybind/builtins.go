package keybind

import (
	"fmt"
	"slices"
)

// BuiltinProfiles returns the shipped keybinding profiles seeded into godeep.db.
func BuiltinProfiles() []Profile {
	return []Profile{
		macosProfile(),
		omarchyProfile(),
	}
}

// Builtin returns one shipped profile by name.
func Builtin(name string) (Profile, bool) {
	n, err := NormalizeName(name)
	if err != nil {
		return Profile{}, false
	}
	for _, p := range BuiltinProfiles() {
		if p.Name == n {
			return p, true
		}
	}
	return Profile{}, false
}

// macosProfile gives macOS default shortcuts in Google Chrome / browsers and
// GUI apps, while deleting or re-scoping conflicting Omarchy bindings and
// keeping workspace switching always reachable on Super+Alt+1..0.
func macosProfile() Profile {
	rules := []Rule{
		// Core Chrome / macOS tab & app lifecycle
		{
			Combo:          "SUPER + W",
			Description:    "Close tab (browser) / Close window",
			When:           "browser",
			Send:           "CTRL + W",
			FallbackAction: "close",
		},
		{
			Combo:          "SUPER + T",
			Description:    "New tab (browser) / Toggle floating",
			When:           "browser",
			Send:           "CTRL + T",
			FallbackAction: "float",
		},
		{
			Combo:       "SUPER + SHIFT + T",
			Description: "Reopen closed tab (browser)",
			When:        "browser",
			Send:        "CTRL + SHIFT + T",
		},
		{
			Combo:          "SUPER + Q",
			Description:    "Quit browser / Close window",
			When:           "browser",
			Action:         "close_app",
			FallbackAction: "quit_app",
		},
		{
			Combo:       "SUPER + ALT + T",
			Description: "Toggle floating/tiling (always)",
			Action:      "float",
		},

		// Navigation, search, reload, save, undo/redo
		{
			Combo:       "SUPER + L",
			Description: "Focus address bar (browser)",
			When:        "browser",
			Send:        "CTRL + L",
		},
		{
			Combo:       "SUPER + R",
			Description: "Reload page (browser)",
			When:        "browser",
			Send:        "CTRL + R",
		},
		{
			Combo:       "SUPER + SHIFT + R",
			Description: "Hard reload page (browser)",
			When:        "browser",
			Send:        "CTRL + SHIFT + R",
		},
		{
			Combo:          "SUPER + F",
			Description:    "Find in page/app (non-terminal) / Fullscreen",
			When:           "not-terminal",
			Send:           "CTRL + F",
			FallbackAction: "fullscreen",
		},
		{
			Combo:       "SUPER + CTRL + F",
			Description: "Toggle fullscreen (macOS Ctrl+Cmd+F)",
			Action:      "fullscreen",
		},
		{
			Combo:       "SUPER + S",
			Description: "Save (non-terminal)",
			When:        "not-terminal",
			Send:        "CTRL + S",
		},
		{
			Combo:       "SUPER + Z",
			Description: "Undo (non-terminal)",
			When:        "not-terminal",
			Send:        "CTRL + Z",
		},
		{
			Combo:       "SUPER + SHIFT + Z",
			Description: "Redo (non-terminal)",
			When:        "not-terminal",
			Send:        "CTRL + SHIFT + Z",
		},
		{
			Combo:          "SUPER + N",
			Description:    "New browser window / New terminal",
			When:           "browser",
			Send:           "CTRL + N",
			FallbackAction: "new_terminal",
		},
		{
			Combo:       "SUPER + SHIFT + N",
			Description: "New incognito window (browser)",
			When:        "browser",
			Send:        "CTRL + SHIFT + N",
		},
		{
			Combo:       "SUPER + BRACKETLEFT",
			Description: "Browser back",
			When:        "browser",
			Send:        "ALT + LEFT",
		},
		{
			Combo:       "SUPER + BRACKETRIGHT",
			Description: "Browser forward",
			When:        "browser",
			Send:        "ALT + RIGHT",
		},
		{
			Combo:          "SUPER + EQUAL",
			Description:    "Zoom in (browser) / Grow split",
			When:           "browser",
			Send:           "CTRL + EQUAL",
			FallbackAction: "ratio_grow",
		},
		{
			Combo:          "SUPER + MINUS",
			Description:    "Zoom out (browser) / Shrink split",
			When:           "browser",
			Send:           "CTRL + MINUS",
			FallbackAction: "ratio_shrink",
		},
		{
			Combo:       "SUPER + D",
			Description: "Bookmark tab (browser)",
			When:        "browser",
			Send:        "CTRL + D",
		},
		{
			Combo:       "SUPER + H",
			Description: "Browser history",
			When:        "browser",
			Send:        "CTRL + H",
		},
		{
			Combo:       "SUPER + P",
			Description: "Print (browser)",
			When:        "browser",
			Send:        "CTRL + P",
		},
		{
			Combo:       "SUPER + SHIFT + B",
			Description: "Toggle bookmarks bar (browser)",
			When:        "browser",
			Send:        "CTRL + SHIFT + B",
		},
		{
			Combo:       "SUPER + ALT + I",
			Description: "Browser DevTools",
			When:        "browser",
			Send:        "CTRL + SHIFT + I",
		},
	}

	rules = append(rules, laterMacKeys()...)

	// Super+1..9: switch browser tab 1..9 when in Chrome, else switch workspace 1..9.
	for i := 1; i <= 9; i++ {
		rules = append(rules, Rule{
			Combo:          fmt.Sprintf("SUPER + %d", i),
			Description:    fmt.Sprintf("Tab %d (browser) / Workspace %d", i, i),
			When:           "browser",
			Send:           fmt.Sprintf("CTRL + %d", i),
			FallbackAction: fmt.Sprintf("workspace:%d", i),
		})
	}
	// Super+0: reset zoom in Chrome, else workspace 10.
	rules = append(rules, Rule{
		Combo:          "SUPER + 0",
		Description:    "Reset zoom (browser) / Workspace 10",
		When:           "browser",
		Send:           "CTRL + 0",
		FallbackAction: "workspace:10",
	})

	// Super+Alt+1..0: always switch workspace 1..10, even while Chrome is focused.
	for i := 1; i <= 9; i++ {
		rules = append(rules, Rule{
			Combo:       fmt.Sprintf("SUPER + ALT + %d", i),
			Description: fmt.Sprintf("Switch to workspace %d (always)", i),
			Action:      fmt.Sprintf("workspace:%d", i),
		})
	}
	rules = append(rules, Rule{
		Combo:       "SUPER + ALT + 0",
		Description: "Switch to workspace 10 (always)",
		Action:      "workspace:10",
	})

	return Profile{
		Name:        "macos",
		Description: "macOS default shortcuts in Chrome & GUI apps; Super+Alt+1..0 always switches workspaces",
		Unbinds: []string{
			// Remove conflicting Omarchy app/layout shortcuts replaced by macOS browser chords
			"SUPER + L",
			"SUPER + SHIFT + T",
			"SUPER + SHIFT + N",
			"SUPER + SHIFT + B",
		},
		Bindings: rules,
		Since:    macVersion,
	}
}

// macVersion counts what laterMacKeys has given to the macos profile.
const macVersion = 1

// laterMacKeys is the rest of what Chromium has on a Mac (shortcuts.go of
// gomiumgio). Other windows keep what the desktop does with these.
func laterMacKeys() (rules []Rule) {
	for _, k := range [][3]string{
		{"SUPER + SHIFT + W", "CTRL + SHIFT + W", "Close window (browser)"},
		{"SUPER + SHIFT + J", "CTRL + J", "Downloads (browser)"},
		{"SUPER + ALT + L", "CTRL + J", "Downloads (browser)"},
		{"SUPER + Y", "CTRL + H", "History (browser)"},
		{"SUPER + G", "CTRL + G", "Find next (browser)"},
		{"SUPER + SHIFT + G", "CTRL + SHIFT + G", "Find previous (browser)"},
		{"SUPER + ALT + B", "CTRL + SHIFT + O", "Bookmarks (browser)"},
		{"SUPER + ALT + U", "CTRL + U", "Page source (browser)"},
		{"SUPER + ALT + J", "CTRL + SHIFT + J", "Console (browser)"},
		{"SUPER + ALT + C", "CTRL + SHIFT + C", "Inspect an element (browser)"},
		{"SUPER + SHIFT + C", "CTRL + SHIFT + C", "Inspect an element (browser)"},
		{"SUPER + COMMA", "CTRL + COMMA", "Settings (browser)"},
		{"SUPER + PERIOD", "ESCAPE", "Stop loading (browser)"},
		{"SUPER + SHIFT + H", "ALT + HOME", "Home page (browser)"},
		{"SUPER + SHIFT + EQUAL", "CTRL + EQUAL", "Zoom in (browser)"},
		{"SUPER + SHIFT + BACKSPACE", "CTRL + SHIFT + DELETE", "Clear browsing data (browser)"},
		{"SUPER + SHIFT + BRACKETRIGHT", "CTRL + PAGEDOWN", "Next tab (browser)"},
		{"SUPER + ALT + RIGHT", "CTRL + PAGEDOWN", "Next tab (browser)"},
		{"SUPER + SHIFT + BRACKETLEFT", "CTRL + PAGEUP", "Previous tab (browser)"},
		{"SUPER + ALT + LEFT", "CTRL + PAGEUP", "Previous tab (browser)"},
	} {
		rules = append(rules, Rule{Combo: k[0], Send: k[1], Description: k[2], When: "browser"})
	}
	return rules
}

// upgraded is a saved profile with the built-in keys that came after it was
// saved. What it says about a key itself stays.
func upgraded(p Profile) Profile {
	if p.Name != "macos" || p.Since >= macVersion {
		return p
	}
	has := map[string]bool{}
	for _, r := range p.Bindings {
		if c, err := NormalizeCombo(r.Combo); err == nil {
			has[c] = true
		}
	}
	p.Bindings = slices.Clone(p.Bindings)
	for _, r := range laterMacKeys() {
		if c, err := NormalizeCombo(r.Combo); err == nil && !has[c] {
			p.Bindings = append(p.Bindings, r)
		}
	}
	p.Since = macVersion
	return p
}

// omarchyProfile keeps stock Omarchy defaults (no macOS browser overrides).
func omarchyProfile() Profile {
	rules := []Rule{
		{Combo: "SUPER + W", Description: "Close window", Action: "close"},
		{Combo: "SUPER + Q", Description: "Close window", Action: "close"},
		{Combo: "SUPER + T", Description: "Toggle window floating/tiling", Action: "float"},
		{Combo: "SUPER + F", Description: "Full screen", Action: "fullscreen"},
	}
	for i := 1; i <= 9; i++ {
		rules = append(rules, Rule{
			Combo:       fmt.Sprintf("SUPER + %d", i),
			Description: fmt.Sprintf("Switch to workspace %d", i),
			Action:      fmt.Sprintf("workspace:%d", i),
		})
	}
	rules = append(rules, Rule{
		Combo:       "SUPER + 0",
		Description: "Switch to workspace 10",
		Action:      "workspace:10",
	})
	return Profile{
		Name:        "omarchy",
		Description: "Stock Omarchy defaults (Super+1..0 workspaces, Super+W/Q close, Super+T float)",
		Bindings:    rules,
	}
}
