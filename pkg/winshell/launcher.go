package winshell

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"godeep/apps/calc"
)

// LauncherAction represents a built-in command surfaced in the Alt+Space Launcher.
type LauncherAction struct {
	ID       string
	Title    string
	Keywords string
	Subtitle string
	Action   string
}

// BuiltinLauncherActions are always available in GoDeep's unified Command Launcher.
func BuiltinLauncherActions() []LauncherAction {
	return []LauncherAction{
		{ID: "cmd_tile_dwindle", Title: "Tile Windows (Dwindle)", Keywords: "tile dwindle layout windows wm", Subtitle: "Arrange open desktop windows in a dwindle split", Action: "tile:dwindle"},
		{ID: "cmd_tile_master", Title: "Tile Windows (Master-Stack)", Keywords: "tile master stack layout windows", Subtitle: "Primary window on left, secondary stack on right", Action: "tile:master"},
		{ID: "cmd_tile_grid", Title: "Tile Windows (Grid)", Keywords: "tile grid layout windows", Subtitle: "Even grid across current monitor", Action: "tile:grid"},
		{ID: "cmd_tile_restore", Title: "Restore Window Placements", Keywords: "tile restore undo windows", Subtitle: "Put tiled windows back where they were", Action: "tile:restore"},
		{ID: "cmd_snap_left", Title: "Snap Active Window Left", Keywords: "snap left half window", Subtitle: "Snap foreground window to left half", Action: "snap:left"},
		{ID: "cmd_snap_right", Title: "Snap Active Window Right", Keywords: "snap right half window", Subtitle: "Snap foreground window to right half", Action: "snap:right"},
		{ID: "cmd_try_15", Title: "Try GoDeep Bar (15 minutes)", Keywords: "try bar topbar dock taskbar preview safe", Subtitle: "Run GoDeep bar overlay for 15m with auto-restore watchdog", Action: "try:15"},
		{ID: "cmd_try_stop", Title: "Restore Windows Taskbar Now", Keywords: "restore taskbar stop try bar undo", Subtitle: "Stop GoDeep bar overlay and bring back Windows taskbar", Action: "try:stop"},
		{ID: "cmd_eco_apply", Title: "EcoQoS: Throttle Minimized Apps", Keywords: "eco speed quiet background cpu battery", Subtitle: "Apply Windows efficiency mode to minimized background apps", Action: "eco:apply"},
		{ID: "cmd_clip", Title: "Clipboard History & Emoji (Win+V)", Keywords: "clipboard history paste emoji cliphist", Subtitle: "Open GoDeep clipboard & emoji picker backed by godeep.db", Action: "surface:cliphist"},
		{ID: "cmd_quick", Title: "Quick Settings & Volume Mixer", Keywords: "quick settings volume mute nightlight audio", Subtitle: "Open GoDeep Quick Settings flyout", Action: "surface:quick"},
		{ID: "cmd_focus_25", Title: "Focus Mode: Start 25 min", Keywords: "focus block distract timer pomodoro", Subtitle: "Start a 25-minute GoDeep Focus session", Action: "focus:25m"},
		{ID: "cmd_winshell", Title: "Open WinShell Control Center", Keywords: "winshell settings taskmgr disk journal", Subtitle: "Open full GoDeep Windows 11 upgrade dashboard", Action: "nav:winshell"},
		{ID: "cmd_banquet", Title: "Open Banquet SQL Browser", Keywords: "sql sqlite database banquet query", Subtitle: "Query godeep.db and apps.db tables", Action: "nav:banquet"},
		{ID: "cmd_gomium", Title: "Launch Gomium Browser", Keywords: "gomium browser web chrome", Subtitle: "Pure-Go web browser", Action: "nav:gomium"},
	}
}

// SearchLauncher evaluates a query across:
//  1. Instant inline calculator (`apps/calc.Eval`)
//  2. Instant `kill <name>` process termination command
//  3. Built-in WinShell / GoDeep commands
//  4. Installed Windows apps (Start Menu + Uninstall registry)
//  5. Indexed NTFS / VFS files
func SearchLauncher(query string, apps []InstalledApp, files []FileEntry, procs []ProcessInfo, limit int) []LauncherHit {
	if limit <= 0 {
		limit = 20
	}
	q := strings.TrimSpace(query)
	low := strings.ToLower(q)
	var hits []LauncherHit

	// 1. Instant inline calculator (reusing GoDeep's pure-Go apps/calc!).
	if q != "" && looksLikeMath(q) {
		if val, err := calc.Eval(q); err == nil {
			res := calc.FormatResult(val)
			hits = append(hits, LauncherHit{
				ID:       "calc_result",
				Kind:     "calc",
				Title:    "= " + res,
				Subtitle: "Calculator (" + q + ") — Enter to copy to clipboard",
				Action:   "copy:" + res,
				Score:    10000,
			})
		}
	}

	// 2. Instant `kill <process>` rows (inspired by WinRust's command bar).
	if strings.HasPrefix(low, "kill ") {
		target := strings.TrimSpace(low[len("kill "):])
		if target != "" {
			for _, p := range procs {
				if p.Protected {
					continue
				}
				if strings.Contains(strings.ToLower(p.Name), target) {
					hits = append(hits, LauncherHit{
						ID:       fmt.Sprintf("kill_%d", p.PID),
						Kind:     "kill",
						Title:    fmt.Sprintf("End %s (PID %d)", p.Name, p.PID),
						Subtitle: fmt.Sprintf("%.1f MB RAM · %d threads", p.WorkingSetMB, p.Threads),
						Action:   fmt.Sprintf("kill:%d", p.PID),
						Score:    9000,
					})
				}
			}
		}
	}

	// 3. Built-in GoDeep WinShell actions.
	for _, a := range BuiltinLauncherActions() {
		sc := scoreMatch(low, a.Title, a.Keywords+" "+a.Subtitle, 600)
		if low == "" {
			sc = 500
		}
		if sc > 0 {
			hits = append(hits, LauncherHit{
				ID:       a.ID,
				Kind:     "cmd",
				Title:    a.Title,
				Subtitle: a.Subtitle,
				Action:   a.Action,
				Score:    sc,
			})
		}
	}

	// 4. Installed Windows apps.
	if low != "" {
		for i, app := range apps {
			sc := scoreMatch(low, app.Name, app.Target, 550)
			if sc > 0 {
				hits = append(hits, LauncherHit{
					ID:       fmt.Sprintf("app_%d", i),
					Kind:     "app",
					Title:    app.Name,
					Subtitle: app.Target,
					Action:   "launch:" + app.Target,
					Score:    sc,
				})
			}
		}
	}

	// 5. Indexed files (ranking documents/shortcuts/folders ahead of system artifacts).
	if low != "" {
		tokens := strings.Fields(low)
		for i, f := range files {
			sc := scoreFile(tokens, f)
			if sc > 0 {
				kind := "file"
				if f.IsDir {
					kind = "folder"
				}
				hits = append(hits, LauncherHit{
					ID:       fmt.Sprintf("file_%d", i),
					Kind:     kind,
					Title:    f.Name,
					Subtitle: f.Dir,
					Action:   "open:" + f.Path,
					Score:    sc,
				})
			}
		}
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return strings.ToLower(hits[i].Title) < strings.ToLower(hits[j].Title)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func looksLikeMath(s string) bool {
	hasDigit := false
	hasOp := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case strings.ContainsRune("+-*/%^()", r):
			hasOp = true
		}
	}
	return hasDigit && (hasOp || strings.Contains(s, "("))
}

func scoreMatch(lowQuery, title, extra string, base int) int {
	if lowQuery == "" {
		return 0
	}
	lt := strings.ToLower(title)
	if lt == lowQuery {
		return base + 400
	}
	if strings.HasPrefix(lt, lowQuery) {
		return base + 250
	}
	if strings.Contains(lt, lowQuery) {
		return base + 150
	}
	le := strings.ToLower(extra)
	tokens := strings.Fields(lowQuery)
	if len(tokens) > 0 {
		all := true
		for _, tok := range tokens {
			if !strings.Contains(lt, tok) && !strings.Contains(le, tok) {
				all = false
				break
			}
		}
		if all {
			return base + 75
		}
	}
	return 0
}

func scoreFile(tokens []string, f FileEntry) int {
	if len(tokens) == 0 {
		return 0
	}
	ln := strings.ToLower(f.Name)
	lp := strings.ToLower(f.Path)
	score := 0
	for _, tok := range tokens {
		switch {
		case ln == tok:
			score += 300
		case strings.HasPrefix(ln, tok):
			score += 180
		case strings.Contains(ln, tok):
			score += 110
		case strings.Contains(lp, tok):
			score += 40
		default:
			return 0
		}
	}
	// File-kind priority bonus (mirrors WinRust place.rs intuition).
	ext := strings.ToLower(filepath.Ext(f.Name))
	switch ext {
	case ".lnk":
		score += 90
	case ".md", ".txt", ".pdf", ".docx", ".xlsx", ".go", ".rs", ".cs", ".py", ".ts":
		score += 60
	case ".exe":
		score += 20
	case ".dll", ".sys", ".tmp", ".log":
		score -= 40
	}
	if f.IsDir {
		score += 45
	}
	if score < 1 {
		score = 1
	}
	return score
}
