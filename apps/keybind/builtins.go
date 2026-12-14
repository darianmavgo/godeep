package keybind

import "fmt"

// BuiltinProfiles returns the shipped keybinding profiles seeded into godeep.db.
func BuiltinProfiles() []Profile {
	return []Profile{
		macosProfile(),
		omarchyProfile(),
		godeepProfile(),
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
			Send:           "CTRL + SHIFT + Q",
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
	}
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

// godeepProfile mirrors GoDeep's native hybrid macOS + Omarchy desktop defaults.
func godeepProfile() Profile {
	rules := []Rule{
		{Combo: "SUPER + W", Description: "Close focused window", Action: "close"},
		{Combo: "SUPER + Q", Description: "Quit / power dialog", Action: "quit_app"},
		{Combo: "SUPER + T", Description: "Toggle floating/tiling", Action: "float"},
		{Combo: "SUPER + F", Description: "Toggle fullscreen", Action: "fullscreen"},
		{Combo: "SUPER + S", Description: "Save (non-terminal)", When: "not-terminal", Send: "CTRL + S"},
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
		Name:        "godeep",
		Description: "GoDeep default hybrid macOS + Omarchy bindings",
		Bindings:    rules,
	}
}
