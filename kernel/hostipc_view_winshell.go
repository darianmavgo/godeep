package kernel

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/apps/cliphist"
	"godeep/pkg/settings"
	ws "godeep/pkg/winshell"
	"github.com/darianmavgo/hostui/hostipc"
	"github.com/darianmavgo/hostui/uiview"
)

var (
	launcherTemplates = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("launcher") })
	barTemplates      = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("bar") })
	cliphistTemplates = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("cliphist") })
	quickTemplates    = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("quick") })
	winshellTemplates = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("winshell") })
)

type winShellUIState struct {
	mu            sync.Mutex
	tab           string // "dashboard" | "search" | "procs" | "tiling" | "journal"
	launcherQuery string
	launcherHits  []ws.LauncherHit
	clipQuery     string
	searchQuery   string
	searchHits    []ws.LauncherHit
	diskReport    *ws.DiskReport
	lastWindows   []ws.WindowInfo
	barWindows    []ws.WindowInfo
}

var sharedWinShellUI = &winShellUIState{
	tab: "dashboard",
}

func (s *hostIPCService) winShellStore(ctx context.Context) *settings.Store {
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil
	}
	return st
}

func (s *hostIPCService) winShellMgr(ctx context.Context) *ws.Manager {
	mgr := ws.Default()
	if st := s.winShellStore(ctx); st != nil {
		mgr.AttachStore(ctx, st)
	}
	return mgr
}

func (s *hostIPCService) notifySurface(action string) {
	if s.hub != nil {
		s.hub.Notify(&hostipc.UIEvent{Event: action})
	}
}

// --- 1. Alt+Space Command Launcher View ("launcher") ---

type launcherHitRow struct {
	Idx      int
	Kind     string
	Title    string
	Subtitle string
}

type launcherViewData struct {
	Query string
	Note  string
	Hits  []launcherHitRow
}

func (s *hostIPCService) launcherView() *uiview.View {
	return &uiview.View{
		Name:      "launcher",
		Templates: launcherTemplates(),
		Data: func(ctx context.Context) (any, error) {
			mgr := s.winShellMgr(ctx)
			sharedWinShellUI.mu.Lock()
			q := sharedWinShellUI.launcherQuery
			sharedWinShellUI.mu.Unlock()

			hits := mgr.Search(q, 12)
			sharedWinShellUI.mu.Lock()
			sharedWinShellUI.launcherHits = hits
			sharedWinShellUI.mu.Unlock()

			rows := make([]launcherHitRow, len(hits))
			for i, h := range hits {
				rows[i] = launcherHitRow{Idx: i, Kind: h.Kind, Title: h.Title, Subtitle: h.Subtitle}
			}
			return launcherViewData{
				Query: q,
				Note:  sharedNotes.get("launcher"),
				Hits:  rows,
			}, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			mgr := s.winShellMgr(ctx)
			switch {
			case id == "launcher_close":
				s.notifySurface("surface:close:launcher")
				return "", nil
			case id == "launcher_query" && event == "submit":
				q := strings.TrimSpace(value)
				sharedWinShellUI.mu.Lock()
				sharedWinShellUI.launcherQuery = q
				sharedWinShellUI.mu.Unlock()
				hits := mgr.Search(q, 12)
				if len(hits) > 0 && q != "" {
					return s.execLauncherAction(ctx, mgr, hits[0].Action, true), nil
				}
				return "Searched: " + q, nil
			case id == "launcher_go" && event == "click":
				q := strings.TrimSpace(formField(value, "launcher_query"))
				sharedWinShellUI.mu.Lock()
				sharedWinShellUI.launcherQuery = q
				sharedWinShellUI.mu.Unlock()
				hits := mgr.Search(q, 12)
				if len(hits) > 0 && q != "" {
					return s.execLauncherAction(ctx, mgr, hits[0].Action, false), nil
				}
				return "Filtered: " + q, nil
			case strings.HasPrefix(id, "hit_") && event == "click":
				idx, err := strconv.Atoi(strings.TrimPrefix(id, "hit_"))
				if err != nil {
					return "", nil
				}
				sharedWinShellUI.mu.Lock()
				var hit ws.LauncherHit
				ok := idx >= 0 && idx < len(sharedWinShellUI.launcherHits)
				if ok {
					hit = sharedWinShellUI.launcherHits[idx]
				}
				sharedWinShellUI.mu.Unlock()
				if ok {
					return s.execLauncherAction(ctx, mgr, hit.Action, true), nil
				}
			}
			return "", nil
		},
	}
}

func (s *hostIPCService) execLauncherAction(ctx context.Context, mgr *ws.Manager, action string, closeAfter bool) string {
	kind, arg, _ := strings.Cut(action, ":")
	var note string
	switch kind {
	case "copy":
		if err := ws.WriteClipboardText(arg); err != nil {
			note = "Copy failed: " + err.Error()
		} else {
			note = "Copied to clipboard: " + arg
		}
	case "kill":
		if pid, err := strconv.ParseUint(arg, 10, 32); err == nil {
			if err := ws.KillProcess(uint32(pid)); err != nil {
				note = "End process error: " + err.Error()
			} else {
				note = fmt.Sprintf("Terminated PID %d", pid)
			}
		}
	case "launch", "open":
		if err := ws.LaunchTarget(arg); err != nil {
			note = "Launch error: " + err.Error()
		} else {
			note = "Opened: " + arg
		}
	case "tile":
		if arg == "restore" {
			_ = ws.RestoreTilePlacements()
			note = "Restored window placements"
		} else {
			n, err := mgr.TileCurrentMonitor(ws.TileMode(arg))
			if err != nil {
				note = err.Error()
			} else {
				note = fmt.Sprintf("Tiled %d windows (%s)", n, arg)
			}
		}
	case "snap":
		if err := ws.SnapForegroundWindow(ws.SnapZone(arg), mgr.Config().TileGapPx); err != nil {
			note = err.Error()
		} else {
			note = "Snapped window " + arg
		}
	case "try":
		if arg == "stop" {
			st := mgr.StopTryMode(ctx)
			s.notifySurface("surface:close:bar")
			note = st.RestoreNote
		} else {
			mins, _ := strconv.Atoi(arg)
			st, _ := mgr.StartTryMode(ctx, mins, mgr.Config().BarEdge, true)
			s.notifySurface("surface:open:bar")
			note = st.RestoreNote
		}
	case "eco":
		th, re := mgr.ApplyEcoPass()
		note = fmt.Sprintf("EcoQoS pass: throttled %d, restored %d", th, re)
	case "focus":
		_, err := s.focusAction(ctx, &hostipc.FocusActionParams{Action: "start", Spec: arg})
		if err != nil {
			note = "Focus: " + err.Error()
		} else {
			note = "Started Focus timer (" + arg + ")"
		}
	case "surface":
		s.notifySurface("surface:open:" + arg)
		note = "Opened " + arg
	case "nav":
		note = s.navigateAddress(ctx, "apps.db;"+arg, true)
		s.notifySurface("activate")
	default:
		note = "Action: " + action
	}
	if closeAfter && kind != "copy" {
		s.notifySurface("surface:close:launcher")
	}
	return note
}

// --- 2. GoDeep Topbar / Dock Overlay View ("bar") ---

type barWinItem struct {
	Idx        int
	Label      string
	Foreground bool
}

type barViewData struct {
	Windows      []barWinItem
	AudioText    string
	PerfText     string
	ClockText    string
	TryActive    bool
	TryRemaining string
}

func (s *hostIPCService) barView() *uiview.View {
	return &uiview.View{
		Name:      "bar",
		Templates: barTemplates(),
		Data: func(ctx context.Context) (any, error) {
			mgr := s.winShellMgr(ctx)
			st := mgr.Status(ctx)

			allWins := ws.EnumWindows()
			var tileable []ws.WindowInfo
			var items []barWinItem
			for _, w := range allWins {
				if !ws.IsTileable(w) {
					continue
				}
				lbl := w.Title
				if len(lbl) > 26 {
					lbl = lbl[:25] + "…"
				}
				items = append(items, barWinItem{
					Idx:        len(tileable),
					Label:      lbl,
					Foreground: w.Foreground,
				})
				tileable = append(tileable, w)
				if len(tileable) >= 12 {
					break
				}
			}
			sharedWinShellUI.mu.Lock()
			sharedWinShellUI.barWindows = tileable
			sharedWinShellUI.mu.Unlock()

			audioTxt := fmt.Sprintf("%d%%", st.Audio.VolumePct)
			if st.Audio.Muted {
				audioTxt = "Muted"
			}
			perfTxt := fmt.Sprintf("RAM %d%%", st.Perf.RAMUsedPct)
			if st.Perf.BatteryPct >= 0 {
				perfTxt += fmt.Sprintf(" · 🔋%d%%", st.Perf.BatteryPct)
			}
			tryRem := ""
			if st.TryMode.Active {
				tryRem = st.TryMode.Remaining(time.Now()).Round(time.Second).String()
			}
			return barViewData{
				Windows:      items,
				AudioText:    audioTxt,
				PerfText:     perfTxt,
				ClockText:    time.Now().Format("15:04"),
				TryActive:    st.TryMode.Active,
				TryRemaining: tryRem,
			}, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			mgr := s.winShellMgr(ctx)
			switch {
			case id == "bar_launcher":
				s.notifySurface("surface:toggle:launcher")
			case id == "bar_tile":
				n, err := mgr.TileCurrentMonitor(mgr.Config().TileMode)
				if err != nil {
					return err.Error(), nil
				}
				return fmt.Sprintf("Tiled %d windows", n), nil
			case id == "bar_clip":
				s.notifySurface("surface:toggle:cliphist")
			case id == "bar_quick":
				s.notifySurface("surface:toggle:quick")
			case id == "bar_restore":
				mgr.StopTryMode(ctx)
				_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.BarEnabled = false })
				s.notifySurface("surface:close:bar")
				return "Restored Windows taskbar", nil
			case strings.HasPrefix(id, "win_"):
				idx, err := strconv.Atoi(strings.TrimPrefix(id, "win_"))
				if err == nil {
					sharedWinShellUI.mu.Lock()
					var hwnd uintptr
					if idx >= 0 && idx < len(sharedWinShellUI.barWindows) {
						hwnd = sharedWinShellUI.barWindows[idx].HWND
					}
					sharedWinShellUI.mu.Unlock()
					if hwnd != 0 {
						_ = ws.FocusWindow(hwnd)
					}
				}
			}
			return "", nil
		},
	}
}

// --- 3. Clipboard History & Emoji Flyout View ("cliphist") ---

type clipItemRow struct {
	ID      int
	Preview string
	Meta    string
	Pinned  bool
}

type emojiRow struct {
	Idx  int
	Char string
	Name string
}

type cliphistViewData struct {
	Query  string
	Note   string
	Items  []clipItemRow
	Emojis []emojiRow
}

func (s *hostIPCService) cliphistView() *uiview.View {
	return &uiview.View{
		Name:      "cliphist",
		Templates: cliphistTemplates(),
		Data: func(ctx context.Context) (any, error) {
			store := cliphist.NewStore(s.winShellStore(ctx))
			_ = store.Load(ctx)

			sharedWinShellUI.mu.Lock()
			q := sharedWinShellUI.clipQuery
			sharedWinShellUI.mu.Unlock()

			entries := store.Search(q)
			items := make([]clipItemRow, 0, len(entries))
			for _, e := range entries {
				prev := strings.ReplaceAll(strings.TrimSpace(e.Text), "\n", " ↵ ")
				if len(prev) > 90 {
					prev = prev[:89] + "…"
				}
				meta := e.Timestamp.Local().Format("15:04:05")
				if e.Pinned {
					meta = "Pinned · " + meta
				}
				items = append(items, clipItemRow{ID: e.ID, Preview: prev, Meta: meta, Pinned: e.Pinned})
				if len(items) >= 20 {
					break
				}
			}
			em := cliphist.SearchEmoji(q, "All")
			if len(em) > 18 {
				em = em[:18]
			}
			emojis := make([]emojiRow, len(em))
			for i, e := range em {
				emojis[i] = emojiRow{Idx: i, Char: e.Char, Name: e.Name}
			}
			return cliphistViewData{
				Query:  q,
				Note:   sharedNotes.get("cliphist"),
				Items:  items,
				Emojis: emojis,
			}, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			store := cliphist.NewStore(s.winShellStore(ctx))
			_ = store.Load(ctx)

			switch {
			case id == "clip_close":
				s.notifySurface("surface:close:cliphist")
				return "", nil
			case id == "clip_query" && event == "submit":
				sharedWinShellUI.mu.Lock()
				sharedWinShellUI.clipQuery = strings.TrimSpace(value)
				sharedWinShellUI.mu.Unlock()
				return "Filtered clipboard", nil
			case id == "clip_filter_go":
				sharedWinShellUI.mu.Lock()
				sharedWinShellUI.clipQuery = strings.TrimSpace(formField(value, "clip_query"))
				sharedWinShellUI.mu.Unlock()
				return "Filtered clipboard", nil
			case id == "clip_capture":
				txt, err := ws.ReadClipboardText()
				if err != nil {
					return "Capture failed: " + err.Error(), nil
				}
				if strings.TrimSpace(txt) == "" {
					return "Windows clipboard is empty", nil
				}
				_, _ = store.Add(ctx, txt)
				return "Captured clipboard text into godeep.db", nil
			case strings.HasPrefix(id, "clip_copy_"):
				idNum, _ := strconv.Atoi(strings.TrimPrefix(id, "clip_copy_"))
				for _, e := range store.Entries() {
					if e.ID == idNum {
						if err := ws.WriteClipboardText(e.Text); err != nil {
							return "Copy failed: " + err.Error(), nil
						}
						s.notifySurface("surface:close:cliphist")
						return "Copied entry to Windows clipboard", nil
					}
				}
			case strings.HasPrefix(id, "clip_pin_"):
				idNum, _ := strconv.Atoi(strings.TrimPrefix(id, "clip_pin_"))
				_, _, _ = store.TogglePin(ctx, idNum)
				return fmt.Sprintf("Toggled pin on #%d", idNum), nil
			case strings.HasPrefix(id, "clip_rm_"):
				idNum, _ := strconv.Atoi(strings.TrimPrefix(id, "clip_rm_"))
				_, _ = store.Remove(ctx, idNum)
				return fmt.Sprintf("Removed #%d", idNum), nil
			case strings.HasPrefix(id, "emoji_"):
				idx, err := strconv.Atoi(strings.TrimPrefix(id, "emoji_"))
				if err == nil {
					sharedWinShellUI.mu.Lock()
					q := sharedWinShellUI.clipQuery
					sharedWinShellUI.mu.Unlock()
					em := cliphist.SearchEmoji(q, "All")
					if idx >= 0 && idx < len(em) {
						_ = ws.WriteClipboardText(em[idx].Char)
						_, _ = store.Add(ctx, em[idx].Char)
						return "Copied " + em[idx].Char + " (" + em[idx].Name + ")", nil
					}
				}
			}
			return "", nil
		},
	}
}

// --- 4. Quick Settings & Volume Mixer Flyout View ("quick") ---

type quickViewData struct {
	AudioVolume    int
	AudioMuted     bool
	NightLightOn   bool
	QuietMinimized bool
	TryActive      bool
	PerfSummary    string
	Note           string
}

func (s *hostIPCService) quickView() *uiview.View {
	return &uiview.View{
		Name:      "quick",
		Templates: quickTemplates(),
		Data: func(ctx context.Context) (any, error) {
			st := s.winShellMgr(ctx).Status(ctx)
			perf := fmt.Sprintf("RAM: %d%% (%d MB free / %d MB) · %d processes · %d tileable windows",
				st.Perf.RAMUsedPct, st.Perf.AvailRAMMB, st.Perf.TotalRAMMB, st.Perf.ProcessCount, st.WindowCount)
			if st.Perf.BatteryPct >= 0 {
				perf += fmt.Sprintf(" · Battery %d%%", st.Perf.BatteryPct)
			}
			return quickViewData{
				AudioVolume:    st.Audio.VolumePct,
				AudioMuted:     st.Audio.Muted,
				NightLightOn:   st.Config.NightLightOn,
				QuietMinimized: st.Config.QuietMinimized,
				TryActive:      st.TryMode.Active,
				PerfSummary:    perf,
				Note:           sharedNotes.get("quick"),
			}, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			mgr := s.winShellMgr(ctx)
			a := ws.GetAudioState()
			switch id {
			case "quick_close":
				s.notifySurface("surface:close:quick")
			case "q_mute":
				m, err := ws.ToggleMute()
				if err != nil {
					return err.Error(), nil
				}
				return fmt.Sprintf("Audio muted=%v", m), nil
			case "q_vol_down":
				_ = ws.SetMasterVolume(a.VolumePct - 10)
				return fmt.Sprintf("Volume %d%%", max(0, a.VolumePct-10)), nil
			case "q_vol_up":
				_ = ws.SetMasterVolume(a.VolumePct + 10)
				return fmt.Sprintf("Volume %d%%", min(100, a.VolumePct+10)), nil
			case "q_vol_25":
				_ = ws.SetMasterVolume(25)
				return "Volume 25%", nil
			case "q_vol_50":
				_ = ws.SetMasterVolume(50)
				return "Volume 50%", nil
			case "q_vol_75":
				_ = ws.SetMasterVolume(75)
				return "Volume 75%", nil
			case "q_nightlight":
				next := !mgr.Config().NightLightOn
				if err := ws.SetNightLight(next, mgr.Config().NightLightWarm); err != nil {
					return err.Error(), nil
				}
				_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.NightLightOn = next })
				return fmt.Sprintf("Night Light=%v", next), nil
			case "q_eco":
				next := !mgr.Config().QuietMinimized
				_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.QuietMinimized = next })
				if next {
					th, re := mgr.ApplyEcoPass()
					return fmt.Sprintf("EcoQoS ON (throttled %d, restored %d)", th, re), nil
				}
				n := mgr.RestoreAllEco()
				return fmt.Sprintf("EcoQoS OFF (restored %d)", n), nil
			case "q_tile":
				n, err := mgr.TileCurrentMonitor(mgr.Config().TileMode)
				if err != nil {
					return err.Error(), nil
				}
				return fmt.Sprintf("Tiled %d windows", n), nil
			case "q_tile_restore":
				_ = ws.RestoreTilePlacements()
				return "Restored window placements", nil
			case "q_try":
				if mgr.Status(ctx).TryMode.Active {
					st := mgr.StopTryMode(ctx)
					s.notifySurface("surface:close:bar")
					return st.RestoreNote, nil
				}
				st, _ := mgr.StartTryMode(ctx, 15, mgr.Config().BarEdge, true)
				s.notifySurface("surface:open:bar")
				return st.RestoreNote, nil
			case "q_focus25":
				_, err := s.focusAction(ctx, &hostipc.FocusActionParams{Action: "start", Spec: "25m"})
				if err != nil {
					return err.Error(), nil
				}
				return "Started Focus 25m", nil
			}
			return "", nil
		},
	}
}

// --- 5. Full WinShell Control Center View ("winshell" & embedded in "app") ---

type wsDiskDirRow struct {
	Path      string
	SizeText  string
	ShareText string
}

type wsProcRow struct {
	PID       uint32
	Name      string
	RAMText   string
	Threads   uint32
	Protected bool
}

type wsWinRow struct {
	Idx         int
	ProcessName string
	Title       string
	RectText    string
}

type winShellViewData struct {
	Tab            string
	IsDash         bool
	IsSearch       bool
	IsProcs        bool
	IsTiling       bool
	IsJournal      bool
	Note           string
	RAMText        string
	AudioText      string
	MonitorText    string
	FullscreenText string
	TryStatusText  string
	EdgeTop        bool
	EdgeBottom     bool
	EdgeDock       bool
	NightLightOn   bool
	QuietMinimized bool
	SearchQuery    string
	IndexedCount   int
	SearchHits     []launcherHitRow
	HasDiskReport  bool
	DiskSummary    string
	DiskDirs       []wsDiskDirRow
	Procs          []wsProcRow
	BootDiags      []ws.BootDiagnostic
	WindowCount    int
	Windows        []wsWinRow
	JournalCount   int
	JournalEntries []ws.JournalEntry
}

func (s *hostIPCService) buildWinShellData(ctx context.Context) winShellViewData {
	mgr := s.winShellMgr(ctx)
	st := mgr.Status(ctx)

	sharedWinShellUI.mu.Lock()
	tab := sharedWinShellUI.tab
	sq := sharedWinShellUI.searchQuery
	rep := sharedWinShellUI.diskReport
	sharedWinShellUI.mu.Unlock()
	if tab == "" {
		tab = "dashboard"
	}

	audioTxt := fmt.Sprintf("%d%%", st.Audio.VolumePct)
	if !st.Audio.Available {
		audioTxt = "Unavailable"
	} else if st.Audio.Muted {
		audioTxt = fmt.Sprintf("%d%% (Muted)", st.Audio.VolumePct)
	}

	tryTxt := "Inactive — click Try GoDeep Bar to preview GoDeep's top/bottom/dock bar for 15 minutes. Explorer's desktop stays alive (NativeDesktop=true) and the Windows taskbar auto-restores when the timer expires or GoDeep exits."
	if st.TryMode.Active {
		tryTxt = fmt.Sprintf("ACTIVE · %s remaining · %s", st.TryMode.Remaining(time.Now()).Round(time.Second), st.TryMode.RestoreNote)
	}

	d := winShellViewData{
		Tab:            tab,
		IsDash:         tab == "dashboard",
		IsSearch:       tab == "search",
		IsProcs:        tab == "procs",
		IsTiling:       tab == "tiling",
		IsJournal:      tab == "journal",
		Note:           sharedNotes.get("winshell"),
		RAMText:        fmt.Sprintf("%d%% (%d MB free)", st.Perf.RAMUsedPct, st.Perf.AvailRAMMB),
		AudioText:      audioTxt,
		MonitorText:    fmt.Sprintf("%d monitors · %d windows", len(st.Monitors), st.WindowCount),
		FullscreenText: string(st.Fullscreen.Kind),
		TryStatusText:  tryTxt,
		EdgeTop:        st.Config.BarEdge == ws.BarTop,
		EdgeBottom:     st.Config.BarEdge == ws.BarBottom,
		EdgeDock:       st.Config.BarEdge == ws.BarDock,
		NightLightOn:   st.Config.NightLightOn,
		QuietMinimized: st.Config.QuietMinimized,
		SearchQuery:    sq,
		IndexedCount:   st.IndexedFiles,
		WindowCount:    st.WindowCount,
		JournalCount:   st.JournalCount,
	}

	if d.IsSearch {
		hits := mgr.Search(sq, 12)
		sharedWinShellUI.mu.Lock()
		sharedWinShellUI.searchHits = hits
		sharedWinShellUI.mu.Unlock()
		for i, h := range hits {
			d.SearchHits = append(d.SearchHits, launcherHitRow{Idx: i, Kind: h.Kind, Title: h.Title, Subtitle: h.Subtitle})
		}
		if rep != nil {
			d.HasDiskReport = true
			d.DiskSummary = fmt.Sprintf("%s · %s · %d files · %d ms", rep.Root, ws.FormatBytes(rep.TotalBytes), rep.TotalFiles, rep.ElapsedMs)
			for _, dir := range rep.TopDirs {
				d.DiskDirs = append(d.DiskDirs, wsDiskDirRow{
					Path:      dir.Path,
					SizeText:  ws.FormatBytes(dir.Bytes),
					ShareText: fmt.Sprintf("%.1f%%", dir.Percent),
				})
				if len(d.DiskDirs) >= 12 {
					break
				}
			}
		}
	}

	if d.IsProcs {
		procs := ws.ListProcesses()
		for _, p := range procs {
			d.Procs = append(d.Procs, wsProcRow{
				PID:       p.PID,
				Name:      p.Name,
				RAMText:   fmt.Sprintf("%.1f MB", p.WorkingSetMB),
				Threads:   p.Threads,
				Protected: p.Protected,
			})
			if len(d.Procs) >= 20 {
				break
			}
		}
		d.BootDiags = ws.ReadBootDiagnostics(5)
	}

	if d.IsTiling {
		allWins := ws.EnumWindows()
		var tileable []ws.WindowInfo
		for _, w := range allWins {
			if !ws.IsTileable(w) {
				continue
			}
			d.Windows = append(d.Windows, wsWinRow{
				Idx:         len(tileable),
				ProcessName: w.ProcessName,
				Title:       w.Title,
				RectText:    fmt.Sprintf("%dx%d", w.Bounds.Width(), w.Bounds.Height()),
			})
			tileable = append(tileable, w)
			if len(tileable) >= 24 {
				break
			}
		}
		sharedWinShellUI.mu.Lock()
		sharedWinShellUI.lastWindows = tileable
		sharedWinShellUI.mu.Unlock()
	}

	if d.IsJournal {
		if entries, err := mgr.Journal().List(ctx); err == nil {
			d.JournalEntries = entries
		}
	}
	return d
}

func (s *hostIPCService) handleWinShellInput(ctx context.Context, id, event, value string) (string, error) {
	mgr := s.winShellMgr(ctx)

	switch {
	case id == "ws_open_launcher":
		s.notifySurface("surface:toggle:launcher")
		return "Toggled Alt+Space Command Launcher", nil
	case id == "ws_open_clip":
		s.notifySurface("surface:toggle:cliphist")
		return "Toggled Clipboard & Emoji flyout", nil
	case id == "ws_open_quick":
		s.notifySurface("surface:toggle:quick")
		return "Toggled Quick Settings flyout", nil

	case strings.HasPrefix(id, "ws_tab_"):
		tab := strings.TrimPrefix(id, "ws_tab_")
		sharedWinShellUI.mu.Lock()
		sharedWinShellUI.tab = tab
		sharedWinShellUI.mu.Unlock()
		return "WinShell tab: " + tab, nil

	case id == "ws_try_15":
		st, err := mgr.StartTryMode(ctx, 15, mgr.Config().BarEdge, true)
		if err != nil {
			return err.Error(), nil
		}
		s.notifySurface("surface:open:bar")
		return st.RestoreNote, nil
	case id == "ws_try_stop":
		st := mgr.StopTryMode(ctx)
		s.notifySurface("surface:close:bar")
		return st.RestoreNote, nil
	case id == "ws_bar_top", id == "ws_bar_bottom", id == "ws_bar_dock":
		edge := ws.BarEdge(strings.TrimPrefix(id, "ws_bar_"))
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.BarEdge = edge })
		return "Bar edge set to " + string(edge) + " (saved in godeep.db)", nil

	case id == "ws_vol_down":
		a := ws.GetAudioState()
		_ = ws.SetMasterVolume(a.VolumePct - 10)
		return fmt.Sprintf("Master volume %d%%", max(0, a.VolumePct-10)), nil
	case id == "ws_vol_up":
		a := ws.GetAudioState()
		_ = ws.SetMasterVolume(a.VolumePct + 10)
		return fmt.Sprintf("Master volume %d%%", min(100, a.VolumePct+10)), nil
	case id == "ws_vol_mute":
		m, err := ws.ToggleMute()
		if err != nil {
			return err.Error(), nil
		}
		return fmt.Sprintf("Master audio muted=%v", m), nil
	case id == "ws_nightlight":
		next := !mgr.Config().NightLightOn
		if err := ws.SetNightLight(next, mgr.Config().NightLightWarm); err != nil {
			return err.Error(), nil
		}
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.NightLightOn = next })
		return fmt.Sprintf("Night Light=%v", next), nil
	case id == "ws_eco_toggle":
		next := !mgr.Config().QuietMinimized
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.QuietMinimized = next })
		if next {
			th, re := mgr.ApplyEcoPass()
			return fmt.Sprintf("Quiet Minimized ON (throttled=%d restored=%d)", th, re), nil
		}
		n := mgr.RestoreAllEco()
		return fmt.Sprintf("Quiet Minimized OFF (restored=%d)", n), nil

	case id == "ws_search_run" || (id == "ws_search_box" && event == "submit"):
		q := strings.TrimSpace(value)
		if event == "click" {
			q = strings.TrimSpace(formField(value, "ws_search_box"))
		}
		sharedWinShellUI.mu.Lock()
		sharedWinShellUI.searchQuery = q
		sharedWinShellUI.mu.Unlock()
		return "Searched: " + q, nil
	case id == "ws_index_now":
		n, method, err := mgr.RefreshIndex(ctx, "", 100000)
		if err != nil {
			return "Index error: " + err.Error(), nil
		}
		return fmt.Sprintf("Indexed %d files via %s", n, method), nil
	case id == "ws_du_scan":
		rep, err := ws.ScanDiskUsage(ctx, "", 15)
		if err != nil {
			return "Disk scan error: " + err.Error(), nil
		}
		sharedWinShellUI.mu.Lock()
		sharedWinShellUI.diskReport = &rep
		sharedWinShellUI.mu.Unlock()
		return fmt.Sprintf("Scanned %d files (%s) in %d ms via %s", rep.TotalFiles, ws.FormatBytes(rep.TotalBytes), rep.ElapsedMs, rep.Method), nil
	case strings.HasPrefix(id, "ws_hit_"):
		idx, err := strconv.Atoi(strings.TrimPrefix(id, "ws_hit_"))
		if err == nil {
			sharedWinShellUI.mu.Lock()
			var hit ws.LauncherHit
			ok := idx >= 0 && idx < len(sharedWinShellUI.searchHits)
			if ok {
				hit = sharedWinShellUI.searchHits[idx]
			}
			sharedWinShellUI.mu.Unlock()
			if ok {
				return s.execLauncherAction(ctx, mgr, hit.Action, false), nil
			}
		}

	case id == "ws_eco_apply":
		th, re := mgr.ApplyEcoPass()
		return fmt.Sprintf("EcoQoS pass: throttled %d, restored %d", th, re), nil
	case id == "ws_eco_restore":
		n := mgr.RestoreAllEco()
		return fmt.Sprintf("Restored %d processes from EcoQoS", n), nil
	case id == "ws_procs_refresh":
		return "Refreshed Windows process list", nil
	case strings.HasPrefix(id, "ws_eco_pid_"):
		pid, _ := strconv.ParseUint(strings.TrimPrefix(id, "ws_eco_pid_"), 10, 32)
		if err := ws.SetProcessEcoQoS(uint32(pid), true); err != nil {
			return err.Error(), nil
		}
		return fmt.Sprintf("Applied EcoQoS to PID %d", pid), nil
	case strings.HasPrefix(id, "ws_kill_pid_"):
		pid, _ := strconv.ParseUint(strings.TrimPrefix(id, "ws_kill_pid_"), 10, 32)
		if err := ws.KillProcess(uint32(pid)); err != nil {
			return err.Error(), nil
		}
		return fmt.Sprintf("Terminated PID %d", pid), nil

	case id == "ws_tile_dwindle", id == "ws_tile_master", id == "ws_tile_grid":
		mode := ws.TileMode(strings.TrimPrefix(id, "ws_tile_"))
		n, err := mgr.TileCurrentMonitor(mode)
		if err != nil {
			return err.Error(), nil
		}
		return fmt.Sprintf("Tiled %d windows (%s)", n, mode), nil
	case id == "ws_tile_restore":
		_ = ws.RestoreTilePlacements()
		return "Restored saved window positions", nil
	case id == "ws_snap_left":
		if err := ws.SnapForegroundWindow(ws.SnapLeft, mgr.Config().TileGapPx); err != nil {
			return err.Error(), nil
		}
		return "Snapped foreground window left", nil
	case id == "ws_snap_right":
		if err := ws.SnapForegroundWindow(ws.SnapRight, mgr.Config().TileGapPx); err != nil {
			return err.Error(), nil
		}
		return "Snapped foreground window right", nil
	case strings.HasPrefix(id, "ws_focus_win_"):
		idx, err := strconv.Atoi(strings.TrimPrefix(id, "ws_focus_win_"))
		if err == nil {
			sharedWinShellUI.mu.Lock()
			var hwnd uintptr
			if idx >= 0 && idx < len(sharedWinShellUI.lastWindows) {
				hwnd = sharedWinShellUI.lastWindows[idx].HWND
			}
			sharedWinShellUI.mu.Unlock()
			if hwnd != 0 {
				_ = ws.FocusWindow(hwnd)
				return "Focused window", nil
			}
		}

	case id == "ws_journal_rollback":
		n, warns, err := ws.RollbackJournal(ctx, mgr.Journal(), "")
		if err != nil {
			return err.Error(), nil
		}
		if len(warns) > 0 {
			return fmt.Sprintf("Rolled back %d entries (%d warnings: %s)", n, len(warns), warns[0]), nil
		}
		return fmt.Sprintf("Rolled back %d Windows changes cleanly", n), nil
	}
	return "", nil
}

func (s *hostIPCService) winshellView() *uiview.View {
	return &uiview.View{
		Name:      "winshell",
		Templates: winshellTemplates(),
		Data: func(ctx context.Context) (any, error) {
			return s.buildWinShellData(ctx), nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			return s.handleWinShellInput(ctx, id, event, value)
		},
	}
}
