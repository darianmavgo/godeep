package kernel

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"godeep/apps/sh"
	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/uiview"
)

var appTemplates = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("app") })

// appState holds the live UI state for the root "app" view in Go.
// The native container holds zero state of its own.
type appState struct {
	mu          sync.Mutex
	page        string // "overview" | "search" | "stage" | "banquet" | "gomium" | "focus" | "devices" | "events" | "help"
	history     []string
	histIdx     int
	windowSize  string
	theme       string
	active      bool
	lastCmd     string
	lastOut     string
	helpFilter  string
	searchQuery string
	gomiumURL   string
	eventLog    []string
}

func defaultStartPage() string {
	switch p := strings.TrimSpace(os.Getenv("GODEEP_START_PAGE")); p {
	case "overview", "search", "stage", "banquet", "gomium", "focus", "winshell", "devices", "events", "help":
		return p
	default:
		return "overview"
	}
}

func pageAddress(page string) string {
	if page == "banquet" {
		sharedBanquetState.mu.Lock()
		u := sharedBanquetState.url
		sharedBanquetState.mu.Unlock()
		return u
	}
	if page == "search" {
		sharedAppState.mu.Lock()
		q := strings.TrimSpace(sharedAppState.searchQuery)
		sharedAppState.mu.Unlock()
		if q != "" {
			return "apps.db;search?q=" + q
		}
	}
	return "apps.db;" + page
}

// resolveAppPage maps a Banquet bar address or shorthand to a built-in page,
// returning ("", false) when the address targets a database or folder.
func resolveAppPage(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	low = strings.TrimPrefix(low, "godeep://")
	low = strings.TrimPrefix(low, "apps.db;")
	low = strings.TrimPrefix(low, "apps.db/")
	low = strings.TrimPrefix(low, "kernel.db;")
	low = strings.TrimPrefix(low, "kernel.db/")
	if strings.HasPrefix(low, "search?q=") {
		q := strings.TrimSpace(s[len(s)-len(low)+len("search?q="):])
		sharedAppState.mu.Lock()
		sharedAppState.searchQuery = q
		sharedAppState.mu.Unlock()
		return "search", true
	}
	low = strings.TrimSuffix(low, "/")
	switch low {
	case "overview", "hub":
		return "overview", true
	case "search", "find":
		return "search", true
	case "stage", "orbit":
		return "stage", true
	case "gomium", "browser":
		return "gomium", true
	case "focus":
		return "focus", true
	case "winshell", "win11", "shell":
		return "winshell", true
	case "devices", "lsdev":
		return "devices", true
	case "events", "system events", "dmesg", "logs":
		return "events", true
	case "help":
		return "help", true
	case "banquet", "sql", "database":
		return "banquet", true
	default:
		return "", false
	}
}

var sharedAppState = func() *appState {
	p := defaultStartPage()
	addr := "apps.db;" + p
	if p == "banquet" {
		addr = defaultBanquetURL()
	}
	return &appState{
		page:       p,
		history:    []string{addr},
		histIdx:    0,
		windowSize: "—",
		theme:      "dark",
		active:     true,
		gomiumURL:  "https://news.ycombinator.com",
	}
}()

func (a *appState) pushHistory(addr string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if addr == "" {
		return
	}
	if a.histIdx >= 0 && a.histIdx < len(a.history) && a.history[a.histIdx] == addr {
		return
	}
	if a.histIdx+1 < len(a.history) {
		a.history = a.history[:a.histIdx+1]
	}
	a.history = append(a.history, addr)
	if len(a.history) > 64 {
		a.history = a.history[len(a.history)-64:]
	}
	a.histIdx = len(a.history) - 1
}

func (a *appState) recordEvent(line string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ts := time.Now().Format("15:04:05")
	a.eventLog = append([]string{ts + "  " + line}, a.eventLog...)
	if len(a.eventLog) > 25 {
		a.eventLog = a.eventLog[:25]
	}
}

type appViewData struct {
	Title         string
	Page          string
	BarURL        string
	CanBack       bool
	CanFwd        bool
	NavItems      []navItem
	IsOverview    bool
	IsSearch      bool
	IsStage       bool
	IsBanquet     bool
	IsGomium      bool
	IsFocus       bool
	IsWinShell    bool
	IsDevices     bool
	IsEvents      bool
	IsHelp        bool
	StageImage    string
	StageCaption  string
	SysListen     string
	Board         string
	GoVersion     string
	Goroutines    int
	WindowSize    string
	Theme         string
	ActiveText    string
	LastCmd       string
	LastOut       string
	Note          string
	Events        []string
	Devices       []appDeviceRow
	HelpItems     []appHelpItem
	HelpFilter    string
	SearchQuery   string
	SearchHits    []appSearchHit
	GomiumIconURI string
	GomiumURL     string
	GomiumImport  gomiumImportViewData
	Focus         focusViewData
	WinShell      winShellViewData
	Banquet       banquetViewData
}

type appHelpItem struct {
	Name     string
	Usage    string
	Category string
}

type appDeviceRow struct {
	Name       string
	Compatible string
	State      string
}

func (s *hostIPCService) appView() *uiview.View {
	return &uiview.View{
		Name:      "app",
		Templates: appTemplates(),
		Data: func(ctx context.Context) (any, error) {
			sharedAppState.mu.Lock()
			page := sharedAppState.page
			winSize := sharedAppState.windowSize
			theme := sharedAppState.theme
			active := sharedAppState.active
			lastCmd := sharedAppState.lastCmd
			lastOut := sharedAppState.lastOut
			helpFilter := sharedAppState.helpFilter
			searchQuery := sharedAppState.searchQuery
			gomiumURL := sharedAppState.gomiumURL
			events := append([]string(nil), sharedAppState.eventLog...)
			canBack := sharedAppState.histIdx > 0
			canFwd := sharedAppState.histIdx+1 < len(sharedAppState.history)
			var barURL string
			if sharedAppState.histIdx >= 0 && sharedAppState.histIdx < len(sharedAppState.history) {
				barURL = sharedAppState.history[sharedAppState.histIdx]
			}
			sharedAppState.mu.Unlock()

			if page == "banquet" {
				sharedBanquetState.mu.Lock()
				if sharedBanquetState.url != "" {
					barURL = sharedBanquetState.url
				}
				sharedBanquetState.mu.Unlock()
			} else if barURL == "" || (!strings.HasPrefix(barURL, "apps.db;") && !strings.HasPrefix(barURL, "kernel.db;")) {
				barURL = pageAddress(page)
			}

			activeText := "Active"
			if !active {
				activeText = "Inactive"
			}

			d := appViewData{
				Title:         "GoDeep",
				Page:          page,
				BarURL:        barURL,
				CanBack:       canBack,
				CanFwd:        canFwd,
				NavItems:      s.loadNavItems(ctx, page),
				IsOverview:    page == "overview",
				IsSearch:      page == "search",
				IsStage:       page == "stage",
				IsBanquet:     page == "banquet",
				IsGomium:      page == "gomium",
				IsFocus:       page == "focus",
				IsWinShell:    page == "winshell",
				IsDevices:     page == "devices",
				IsEvents:      page == "events",
				IsHelp:        page == "help",
				SysListen:     "sys:resize,activate,deactivate,theme,closing",
				Board:         runtime.GOOS + "/" + runtime.GOARCH,
				GoVersion:     runtime.Version(),
				Goroutines:    runtime.NumGoroutine(),
				WindowSize:    winSize,
				Theme:         theme,
				ActiveText:    activeText,
				LastCmd:       lastCmd,
				LastOut:       lastOut,
				HelpFilter:    helpFilter,
				SearchQuery:   searchQuery,
				GomiumIconURI: gomiumIconURI(),
				GomiumURL:     gomiumURL,
				Note:          sharedNotes.get("app"),
				Events:        events,
			}

			if page == "search" {
				if hits, err := s.searchAppsFTS(ctx, searchQuery); err == nil {
					d.SearchHits = hits
				}
			}

			if page == "stage" {
				d.StageImage, d.StageCaption = orbit.snapshot()
				s.startOrbit()
			}

			if page == "devices" {
				cat := s.buildCatalog(ctx)
				for _, dev := range cat.Devices {
					d.Devices = append(d.Devices, appDeviceRow{
						Name:       dev.Name,
						Compatible: dev.Compatible,
						State:      dev.State,
					})
				}
			}

			if page == "help" {
				cat := s.buildCatalog(ctx)
				q := strings.ToLower(strings.TrimSpace(helpFilter))
				matchHelp := func(name, usage, catName string) bool {
					if q == "" {
						return true
					}
					return strings.Contains(strings.ToLower(name), q) ||
						strings.Contains(strings.ToLower(usage), q) ||
						strings.Contains(strings.ToLower(catName), q)
				}
				for _, cmd := range cat.Commands {
					if matchHelp(cmd.Name, cmd.Usage, cmd.Category) {
						d.HelpItems = append(d.HelpItems, appHelpItem{
							Name:     cmd.Name,
							Usage:    cmd.Usage,
							Category: cmd.Category,
						})
					}
				}
				for _, feat := range cat.Features {
					if feat.Help != "" && matchHelp(feat.Name, feat.Help, "feature") {
						d.HelpItems = append(d.HelpItems, appHelpItem{
							Name:     feat.Name,
							Usage:    feat.Help,
							Category: "feature",
						})
					}
				}
			}

			if page == "gomium" {
				d.GomiumImport = s.buildGomiumImportData(ctx)
			}

			if page == "focus" {
				if fd, err := s.focusView().Data(ctx); err == nil {
					if fv, ok := fd.(focusViewData); ok {
						d.Focus = fv
					}
				}
			}

			if page == "winshell" {
				d.WinShell = s.buildWinShellData(ctx)
			}

			if page == "banquet" {
				d.Banquet = s.banquetData(ctx)
			}

			return d, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			// System events from the empty native container.
			if id == "$sys" || strings.HasPrefix(event, "sys.") {
				switch event {
				case "sys.resize":
					var sz struct {
						Width  int `json:"width"`
						Height int `json:"height"`
					}
					if json.Unmarshal([]byte(value), &sz) == nil && sz.Width > 0 {
						sharedAppState.mu.Lock()
						sharedAppState.windowSize = fmt.Sprintf("%dx%d", sz.Width, sz.Height)
						sharedAppState.mu.Unlock()
					}
					sharedAppState.recordEvent("sys.resize " + value)
				case "sys.activate":
					sharedAppState.mu.Lock()
					sharedAppState.active = true
					sharedAppState.mu.Unlock()
					sharedAppState.recordEvent("sys.activate")
				case "sys.deactivate":
					sharedAppState.mu.Lock()
					sharedAppState.active = false
					sharedAppState.mu.Unlock()
					sharedAppState.recordEvent("sys.deactivate")
				case "sys.theme":
					sharedAppState.mu.Lock()
					sharedAppState.theme = strings.TrimSpace(value)
					sharedAppState.mu.Unlock()
					sharedAppState.recordEvent("sys.theme " + value)
				default:
					sharedAppState.recordEvent(event + " " + value)
				}
				sharedNotes.set("app", event)
				return event, nil
			}

			// Unified Banquet bar navigation (pages, DBs, and Back/Forward).
			if id == "banquet_back" || id == "banquet_fwd" {
				sharedAppState.mu.Lock()
				var target string
				if id == "banquet_back" && sharedAppState.histIdx > 0 {
					sharedAppState.histIdx--
					target = sharedAppState.history[sharedAppState.histIdx]
				} else if id == "banquet_fwd" && sharedAppState.histIdx+1 < len(sharedAppState.history) {
					sharedAppState.histIdx++
					target = sharedAppState.history[sharedAppState.histIdx]
				}
				sharedAppState.mu.Unlock()
				if target != "" {
					return s.navigateAddress(ctx, target, false), nil
				}
				return "", nil
			}
			if id == "banquet_go" || (id == "banquet_bar" && event == "submit") {
				raw := strings.TrimSpace(value)
				if event == "click" {
					raw = strings.TrimSpace(formField(value, "banquet_bar"))
				}
				if raw == "" {
					raw = pageAddress("overview")
				}
				return s.navigateAddress(ctx, raw, true), nil
			}

			// Navigation buttons (from apps.db nav_items).
			if strings.HasPrefix(id, "nav_") {
				target := strings.TrimPrefix(id, "nav_")
				for _, item := range builtinNavItems() {
					if item.ID == target {
						return s.navigateAddress(ctx, item.Address, true), nil
					}
				}
			}

			// SQLite FTS5 Search view.
			if id == "search_go" || (id == "search_input" && event == "submit") {
				q := strings.TrimSpace(value)
				if event == "click" {
					q = strings.TrimSpace(formField(value, "search_input"))
				}
				sharedAppState.mu.Lock()
				sharedAppState.searchQuery = q
				sharedAppState.mu.Unlock()
				return s.navigateAddress(ctx, pageAddress("search"), true), nil
			}
			if id == "search_clear" {
				sharedAppState.mu.Lock()
				sharedAppState.searchQuery = ""
				sharedAppState.mu.Unlock()
				return s.navigateAddress(ctx, "apps.db;search", true), nil
			}
			if strings.HasPrefix(id, "search_open_") {
				rest := strings.TrimPrefix(id, "search_open_")
				kind, hexID, _ := strings.Cut(rest, "_")
				rawID, err := hex.DecodeString(hexID)
				if err == nil {
					itemID := string(rawID)
					if kind == "nav" || kind == "app" {
						for _, e := range s.collectSearchEntries(ctx) {
							if e.Kind == kind && e.ID == itemID {
								return s.navigateAddress(ctx, e.Address, true), nil
							}
						}
					}
					sharedAppState.mu.Lock()
					sharedAppState.helpFilter = itemID
					sharedAppState.mu.Unlock()
					return s.navigateAddress(ctx, "apps.db;help", true), nil
				}
			}

			// Gomium Chrome Import actions.
			if note, handled := s.handleGomiumImportInput(ctx, id); handled {
				sharedNotes.set("app", note)
				return note, nil
			}

			// Gomium browser launcher.
			if id == "launch_gomium" || (id == "gomium_url" && event == "submit") {
				targetURL := strings.TrimSpace(value)
				if event == "click" {
					targetURL = strings.TrimSpace(formField(value, "gomium_url"))
				}
				if targetURL == "" {
					targetURL = "https://news.ycombinator.com"
				}
				sharedAppState.mu.Lock()
				sharedAppState.gomiumURL = targetURL
				sharedAppState.mu.Unlock()
				if exe, err := os.Executable(); err == nil && runtime.GOOS != "godeep" {
					c := exec.Command(exe, "gomium", targetURL)
					c.Dir = filepath.Dir(exe)
					if err := c.Start(); err != nil {
						return "Gomium launch error: " + err.Error(), nil
					}
					sharedNotes.set("app", "Launched Gomium: "+targetURL)
					return "Launched Gomium: " + targetURL, nil
				}
				return "Gomium: " + targetURL, nil
			}

			// Help filter.
			if id == "help_search" || (id == "help_filter" && event == "submit") {
				q := strings.TrimSpace(value)
				if event == "click" {
					q = strings.TrimSpace(formField(value, "help_filter"))
				}
				sharedAppState.mu.Lock()
				sharedAppState.helpFilter = q
				sharedAppState.mu.Unlock()
				return "Filter: " + q, nil
			}
			if id == "help_clear" {
				sharedAppState.mu.Lock()
				sharedAppState.helpFilter = ""
				sharedAppState.mu.Unlock()
				return "Cleared help filter", nil
			}

			// Overview quick-command chips.
			if strings.HasPrefix(id, "quick_") {
				quickCmds := map[string]string{
					"quick_ps":      "ps",
					"quick_df":      "df",
					"quick_dmesg":   "dmesg",
					"quick_sql":     "sql tables",
					"quick_version": "version",
				}
				if cmd, ok := quickCmds[id]; ok {
					sharedAppState.recordEvent("cmd: " + cmd)
					out := s.runQuickCmd(ctx, cmd)
					sharedAppState.mu.Lock()
					sharedAppState.lastCmd = cmd
					sharedAppState.lastOut = out
					sharedAppState.mu.Unlock()
					sharedNotes.set("app", "Ran: "+cmd)
					return "Ran: " + cmd, nil
				}
			}

			// Overview quick command runner.
			if id == "cmd_run" || (id == "cmd_input" && event == "submit") {
				cmd := strings.TrimSpace(value)
				if event == "click" {
					cmd = strings.TrimSpace(formField(value, "cmd_input"))
				}
				if cmd == "" {
					return "Enter a command", nil
				}
				sharedAppState.recordEvent("cmd: " + cmd)
				out := s.runQuickCmd(ctx, cmd)
				sharedAppState.mu.Lock()
				sharedAppState.lastCmd = cmd
				sharedAppState.lastOut = out
				sharedAppState.mu.Unlock()
				sharedNotes.set("app", "Ran: "+cmd)
				return "Ran: " + cmd, nil
			}

			if id == "events_clear" {
				sharedAppState.mu.Lock()
				sharedAppState.eventLog = nil
				sharedAppState.mu.Unlock()
				sharedNotes.set("app", "Cleared events")
				return "Cleared events", nil
			}

			// Forward Focus page actions to focusView.
			sharedAppState.mu.Lock()
			page := sharedAppState.page
			sharedAppState.mu.Unlock()
			if page == "focus" {
				sharedAppState.recordEvent("focus." + id + " (" + event + ")")
				note, err := s.focusView().Input(ctx, id, event, value)
				if err != nil {
					sharedNotes.set("focus", err.Error())
					sharedNotes.set("app", err.Error())
				} else {
					sharedNotes.set("focus", note)
					sharedNotes.set("app", note)
				}
				return note, err
			}

			if page == "winshell" {
				sharedAppState.recordEvent("winshell." + id + " (" + event + ")")
				note, err := s.handleWinShellInput(ctx, id, event, value)
				if err != nil {
					sharedNotes.set("winshell", err.Error())
					sharedNotes.set("app", err.Error())
				} else {
					sharedNotes.set("winshell", note)
					sharedNotes.set("app", note)
				}
				return note, err
			}

			if page == "banquet" {
				sharedAppState.recordEvent("banquet." + id + " (" + event + ")")
				note, err := s.banquetInput(ctx, id, event, value)
				if err == nil && note != "" {
					sharedNotes.set("app", note)
				}
				return note, err
			}

			sharedAppState.recordEvent(id + " " + event + " " + value)
			return "", nil
		},
	}
}

func (s *hostIPCService) navigateAddress(ctx context.Context, raw string, push bool) string {
	raw = strings.TrimSpace(raw)
	if page, ok := resolveAppPage(raw); ok {
		addr := pageAddress(page)
		sharedAppState.mu.Lock()
		sharedAppState.page = page
		sharedAppState.mu.Unlock()
		if push {
			sharedAppState.pushHistory(addr)
		}
		if page == "stage" {
			s.startOrbit()
		} else {
			orbit.stop()
		}
		sharedAppState.recordEvent("nav -> " + addr)
		sharedNotes.set("app", "Switched to "+page)
		return "Switched to " + page
	}

	// Database / folder Banquet URL: switch to banquet view and evaluate it.
	sharedAppState.mu.Lock()
	sharedAppState.page = "banquet"
	sharedAppState.mu.Unlock()
	orbit.stop()
	s.evalBanquet(ctx, raw, push)
	if !push {
		// evalBanquet skips pushHistory when push==false; ensure page state matches.
		sharedAppState.recordEvent("banquet -> " + raw)
	}
	sharedNotes.set("app", "Banquet: "+raw)
	return "Banquet: " + raw
}

func (s *hostIPCService) runQuickCmd(ctx context.Context, cmd string) string {
	if s.tab == nil || s.proc == nil {
		return "(no proc table)"
	}
	var buf bytes.Buffer
	cmdEnv := s.env
	cmdEnv.TTY = nil
	cmdEnv.Out = &buf
	child := s.tab.Spawn(ctx, s.proc.PID, proc.Spec{
		Name:   "ui-exec",
		Args:   []string{"-c", cmd},
		Stdout: &buf,
		Main:   sh.Main(cmdEnv),
	})
	err := child.Wait(ctx)
	out := strings.TrimSpace(buf.String())
	if err != nil {
		if out != "" {
			return out + "\nerror: " + err.Error()
		}
		return "error: " + err.Error()
	}
	if out == "" {
		return "(ok)"
	}
	return out
}
