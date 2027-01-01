package kernel

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed views/gomium_icon.png
var embeddedGomiumIcon []byte

type navItem struct {
	ID         string
	Label      string
	IconGlyph  string
	IconURI    string
	HasIconURI bool
	Address    string
	Category   string
	Summary    string
	SortOrder  int
	Active     bool
}

type appSearchHit struct {
	ID       string
	Kind     string
	Title    string
	Category string
	Summary  string
	Address  string
	ActionID string
}

type appsCatalogEntry struct {
	Kind     string
	ID       string
	Title    string
	Category string
	Summary  string
	Address  string
}

var (
	gomiumIconOnce sync.Once
	gomiumIconFile string
)

// gomiumIconURI returns a file:// URI to the Gomium icon PNG on disk so WPF
// Image controls can render it directly inside dynamic XAML views.
func gomiumIconURI() string {
	gomiumIconOnce.Do(func() {
		// Prefer a user-supplied Gomium icon if present.
		var candidates []string
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			candidates = append(candidates, filepath.Join(local, "GoDeep", "icons", "gomium.png"))
		}
		candidates = append(candidates, filepath.Join("assets", "logo", "gomium.png"))
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				if abs, err := filepath.Abs(c); err == nil {
					gomiumIconFile = fileURI(abs)
					return
				}
			}
		}

		var dst string
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			dst = filepath.Join(local, "GoDeep", "icons", "gomium.png")
		} else {
			dst = filepath.Join(os.TempDir(), "godeep-gomium-icon.png")
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err == nil {
			if _, statErr := os.Stat(dst); statErr != nil {
				_ = os.WriteFile(dst, embeddedGomiumIcon, 0o644)
			}
			gomiumIconFile = fileURI(dst)
		}
	})
	return gomiumIconFile
}

func defaultAppsDBPath() string {
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		return filepath.Join(local, "GoDeep", "User Data", "godeep", "apps.db")
	}
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "GoDeep", "User Data", "godeep", "apps.db")
	}
	return filepath.Join(os.TempDir(), "godeep-apps.db")
}

func builtinNavItems() []navItem {
	gIcon := gomiumIconURI()
	return []navItem{
		{ID: "overview", Label: "Overview", IconGlyph: "\uE80F", Address: "apps.db;overview", Category: "System", Summary: "Target status, goroutines, and quick command runner", SortOrder: 1},
		{ID: "search", Label: "Search", IconGlyph: "\uE721", Address: "apps.db;search", Category: "System", Summary: "SQLite FTS5 full-text search across apps, views, and commands", SortOrder: 2},
		{ID: "stage", Label: "Stage", IconGlyph: "\uE768", Address: "apps.db;stage", Category: "Media", Summary: "Live 3D raytraced WebAssembly stage (wazero)", SortOrder: 3},
		{ID: "banquet", Label: "Banquet", IconGlyph: "\uE8F1", Address: "apps.db;nav_items[0:50]", Category: "Data", Summary: "SQLite & folder browser with Banquet URLs", SortOrder: 4},
		{ID: "gomium", Label: "Gomium", IconGlyph: "\uE774", IconURI: gIcon, HasIconURI: gIcon != "", Address: "apps.db;gomium", Category: "Browser", Summary: "Pure-Go web browser and Chromium-parity engine", SortOrder: 5},
		{ID: "focus", Label: "Focus", IconGlyph: "\uE72E", Address: "apps.db;focus", Category: "Productivity", Summary: "Distraction blocker and timed focus sessions", SortOrder: 6},
		{ID: "winshell", Label: "Win11 Shell", IconGlyph: "\uE770", Address: "apps.db;winshell", Category: "System", Summary: "Windows 11 launcher, MFT disk analyzer, EcoQoS task manager, tiling, bar overlay & Try Mode", SortOrder: 7},
		{ID: "devices", Label: "Devices", IconGlyph: "\uE7F4", Address: "apps.db;devices", Category: "Hardware", Summary: "Registered GoDeep device drivers and status", SortOrder: 8},
		{ID: "events", Label: "System Events", IconGlyph: "\uE9D9", Address: "apps.db;events", Category: "Diagnostics", Summary: "Live hostipc window, theme, and input events", SortOrder: 9},
		{ID: "help", Label: "Help", IconGlyph: "\uE897", Address: "apps.db;help", Category: "Reference", Summary: "Built-in shell commands, tools, and features", SortOrder: 10},
	}
}

func builtinDesktopApps() []appsCatalogEntry {
	return []appsCatalogEntry{
		{Kind: "app", ID: "gomium", Title: "Gomium", Category: "Browser", Summary: "Pure-Go web browser with multi-tier V8 JS/Wasm engine and Blink-parity CSS/layout/paint", Address: "apps.db;gomium"},
		{Kind: "app", ID: "edit", Title: "Edit", Category: "Developer", Summary: "Pure-Go code & text editor with tabs, project search, and Go diagnostics", Address: "apps.db;overview"},
		{Kind: "app", ID: "sqliter", Title: "Sqliter", Category: "Data", Summary: "SQLite table browser with Banquet URLs, filtering, sorting, and live editing", Address: "apps.db;nav_items[0:50]"},
		{Kind: "app", ID: "pdfview", Title: "PDF Viewer", Category: "Productivity", Summary: "Pure-Go PDF reader and renderer", Address: "apps.db;help"},
		{Kind: "app", ID: "taskmgr", Title: "Task Manager", Category: "System", Summary: "Live process, goroutine, and memory monitor", Address: "apps.db;overview"},
		{Kind: "app", ID: "calc", Title: "Calculator", Category: "Utilities", Summary: "Scientific and programmer expression calculator", Address: "apps.db;help"},
		{Kind: "app", ID: "clock", Title: "Clock & Calendar", Category: "Utilities", Summary: "World clocks, timers, alarms, and calendar", Address: "apps.db;help"},
		{Kind: "app", ID: "cliphist", Title: "Clipboard & Emoji", Category: "Utilities", Summary: "Persistent clipboard history and emoji picker backed by godeep.db", Address: "apps.db;help"},
		{Kind: "app", ID: "doc", Title: "Doc", Category: "Productivity", Summary: "Table-backed Markdown and structured document editor", Address: "apps.db;help"},
		{Kind: "app", ID: "focus", Title: "Focus", Category: "Productivity", Summary: "Site blocker with timed focus sessions", Address: "apps.db;focus"},
		{Kind: "app", ID: "sh", Title: "GoDeep Shell", Category: "System", Summary: "POSIX/Bash shell with built-in git, ssh, curl, sql, and VFS", Address: "apps.db;overview"},
	}
}

func (s *hostIPCService) collectSearchEntries(ctx context.Context) []appsCatalogEntry {
	var out []appsCatalogEntry
	for _, n := range builtinNavItems() {
		out = append(out, appsCatalogEntry{
			Kind:     "nav",
			ID:       n.ID,
			Title:    n.Label,
			Category: n.Category,
			Summary:  n.Summary,
			Address:  n.Address,
		})
	}
	out = append(out, builtinDesktopApps()...)
	cat := s.buildCatalog(ctx)
	for _, cmd := range cat.Commands {
		out = append(out, appsCatalogEntry{
			Kind:     "command",
			ID:       cmd.Name,
			Title:    cmd.Name,
			Category: cmd.Category,
			Summary:  cmd.Usage,
			Address:  "apps.db;help",
		})
	}
	for _, feat := range cat.Features {
		if feat.Help != "" {
			out = append(out, appsCatalogEntry{
				Kind:     "feature",
				ID:       feat.Name,
				Title:    feat.Name,
				Category: "feature",
				Summary:  feat.Help,
				Address:  "apps.db;help",
			})
		}
	}
	return out
}
