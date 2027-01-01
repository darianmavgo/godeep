package winshell

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// HotkeyEvent is emitted asynchronously from the non-blocking Windows keyboard
// hook or WinEvent watcher.
type HotkeyEvent struct {
	Action string // e.g. "surface:launcher", "surface:cliphist", "tile:toggle", "snap:left"
	At     time.Time
}

// Manager coordinates all GoDeep WinShell subsystems (config, journal, file
// index, installed apps, EcoQoS tracking, tiling placements, Try Mode, and
// platform hooks) as a single Go service backed by godeep.db.
type Manager struct {
	mu           sync.RWMutex
	store        *settings.Store
	journal      *Journal
	config       ShellConfig
	tryCtrl      *TryController
	files        []FileEntry
	indexMethod  string
	apps         []InstalledApp
	ecoPIDs      map[uint32]bool
	hooksRunning bool
	onAction     func(action string)
	onClipText   func(text string)
}

var (
	defaultMgrOnce sync.Once
	defaultMgr     *Manager
)

// Default returns the process-wide WinShell Manager.
func Default() *Manager {
	defaultMgrOnce.Do(func() {
		m := &Manager{
			config:  DefaultShellConfig(),
			ecoPIDs: make(map[uint32]bool),
		}
		m.journal = OpenJournal(nil)
		m.tryCtrl = NewTryController(func(reason string) {
			_ = m.RestoreDesktopShell(context.Background())
			m.emit("surface:close:bar")
			m.emit("try:ended:" + reason)
		})
		defaultMgr = m
	})
	return defaultMgr
}

// AttachStore binds godeep.db to the Manager and loads saved ShellConfig.
func (m *Manager) AttachStore(ctx context.Context, st *settings.Store) {
	if st == nil {
		return
	}
	m.mu.Lock()
	m.store = st
	m.journal = OpenJournal(st)
	m.config = LoadConfig(ctx, st)
	m.mu.Unlock()
}

// SetCallbacks installs callbacks for hotkey/overlay actions and clipboard sync.
func (m *Manager) SetCallbacks(onAction func(action string), onClipText func(text string)) {
	m.mu.Lock()
	m.onAction = onAction
	m.onClipText = onClipText
	m.mu.Unlock()
}

func (m *Manager) emit(action string) {
	m.mu.RLock()
	fn := m.onAction
	m.mu.RUnlock()
	if fn != nil {
		fn(action)
	}
}

// Config returns the active ShellConfig.
func (m *Manager) Config() ShellConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// UpdateConfig mutates and persists ShellConfig in godeep.db.
func (m *Manager) UpdateConfig(ctx context.Context, fn func(*ShellConfig)) (ShellConfig, error) {
	m.mu.Lock()
	fn(&m.config)
	cfg := m.config
	st := m.store
	m.mu.Unlock()
	return cfg, SaveConfig(ctx, st, cfg)
}

// Journal returns the transactional rollback journal.
func (m *Manager) Journal() *Journal {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.journal
}

// Status collects a live snapshot of all WinShell subsystems.
func (m *Manager) Status(ctx context.Context) StatusSnapshot {
	cfg := m.Config()
	mons := EnumMonitors()
	wins := EnumWindows()
	tileable := 0
	for _, w := range wins {
		if IsTileable(w) {
			tileable++
		}
	}
	entries, _ := m.Journal().List(ctx)

	m.mu.RLock()
	ecoCount := len(m.ecoPIDs)
	idxCount := len(m.files)
	idxMethod := m.indexMethod
	hooks := m.hooksRunning
	m.mu.RUnlock()

	return StatusSnapshot{
		Supported:      IsWindowsHost(),
		Platform:       runtime.GOOS + "/" + runtime.GOARCH,
		Config:         cfg,
		TryMode:        m.tryCtrl.Snapshot(),
		Fullscreen:     QueryFullscreenState(),
		Perf:           QuerySystemPerf(),
		Audio:          GetAudioState(),
		Monitors:       mons,
		WindowCount:    tileable,
		EcoActiveCount: ecoCount,
		IndexedFiles:   idxCount,
		IndexMethod:    idxMethod,
		JournalCount:   len(entries),
		HooksRunning:   hooks,
	}
}

// RefreshApps discovers Start Menu and installed Windows applications.
func (m *Manager) RefreshApps() []InstalledApp {
	apps := DiscoverInstalledApps()
	m.mu.Lock()
	m.apps = apps
	m.mu.Unlock()
	return apps
}

// RefreshIndex indexes root (default user profile or C:\) using NTFS $MFT when
// elevated or high-speed Win32 directory walk with IoPriorityHintVeryLow.
func (m *Manager) RefreshIndex(ctx context.Context, root string, maxFiles int) (int, string, error) {
	cfg := m.Config()
	files, method, err := IndexFiles(ctx, root, cfg.ExcludeDirs, maxFiles)
	if err != nil {
		return 0, method, err
	}
	m.mu.Lock()
	m.files = files
	m.indexMethod = method
	m.mu.Unlock()
	return len(files), method, nil
}

// Search executes a unified Launcher query against calc, commands, apps, files, and processes.
func (m *Manager) Search(query string, limit int) []LauncherHit {
	m.mu.RLock()
	apps := m.apps
	files := m.files
	m.mu.RUnlock()
	if len(apps) == 0 && IsWindowsHost() {
		apps = m.RefreshApps()
	}
	var procs []ProcessInfo
	if IsWindowsHost() && len(query) >= 5 && (query[:5] == "kill " || query[:5] == "KILL ") {
		procs = ListProcesses()
	}
	return SearchLauncher(query, apps, files, procs, limit)
}

// ApplyEcoPass evaluates minimized windows and applies/restores EcoQoS on Windows.
func (m *Manager) ApplyEcoPass() (throttled, restored int) {
	if !IsWindowsHost() {
		return 0, 0
	}
	wins := EnumWindows()
	procs := ListProcesses()
	m.mu.Lock()
	cur := make(map[uint32]bool, len(m.ecoPIDs))
	for k, v := range m.ecoPIDs {
		cur[k] = v
	}
	m.mu.Unlock()

	toThrottle, toRestore := SelectEcoCandidates(wins, procs, cur)
	for _, pid := range toThrottle {
		if err := SetProcessEcoQoS(pid, true); err == nil {
			m.mu.Lock()
			m.ecoPIDs[pid] = true
			m.mu.Unlock()
			throttled++
		}
	}
	for _, pid := range toRestore {
		if err := SetProcessEcoQoS(pid, false); err == nil {
			m.mu.Lock()
			delete(m.ecoPIDs, pid)
			m.mu.Unlock()
			restored++
		}
	}
	return throttled, restored
}

// RestoreAllEco removes EcoQoS from every process GoDeep throttled.
func (m *Manager) RestoreAllEco() int {
	m.mu.Lock()
	pids := make([]uint32, 0, len(m.ecoPIDs))
	for pid := range m.ecoPIDs {
		pids = append(pids, pid)
	}
	m.ecoPIDs = make(map[uint32]bool)
	m.mu.Unlock()
	n := 0
	for _, pid := range pids {
		if SetProcessEcoQoS(pid, false) == nil {
			n++
		}
	}
	return n
}

// StartTryMode launches a non-destructive time-boxed GoDeep Bar session.
func (m *Manager) StartTryMode(ctx context.Context, minutes int, edge BarEdge, hideStock bool) (TryModeState, error) {
	cfg := m.Config()
	if edge == "" {
		edge = cfg.BarEdge
	}
	hid := false
	if hideStock && IsWindowsHost() {
		if err := HideStockTaskbar(ctx, m.Journal()); err == nil {
			hid = true
		}
		if edge != BarDock {
			mons := EnumMonitors()
			for _, mon := range mons {
				if mon.Primary {
					_ = ReserveMonitorWorkArea(ctx, m.Journal(), mon, edge, cfg.BarHeightPx)
				}
			}
		}
	}
	st := m.tryCtrl.Start(time.Now(), minutes, edge, hid)
	m.emit("surface:open:bar")
	return st, nil
}

// StopTryMode immediately restores the Windows taskbar & work area.
func (m *Manager) StopTryMode(ctx context.Context) TryModeState {
	st := m.tryCtrl.Expire("user stopped")
	_ = m.RestoreDesktopShell(ctx)
	return st
}

// RestoreDesktopShell restores taskbar visibility, monitor work areas, and EcoQoS.
func (m *Manager) RestoreDesktopShell(ctx context.Context) error {
	m.RestoreAllEco()
	if !IsWindowsHost() {
		return nil
	}
	_ = RestoreStockTaskbar()
	_ = RestoreWorkAreas()
	_ = RestoreTilePlacements()
	return nil
}

// TileCurrentMonitor arranges tileable windows on the primary monitor.
func (m *Manager) TileCurrentMonitor(mode TileMode) (int, error) {
	if !IsWindowsHost() {
		return 0, fmt.Errorf("winshell: window tiling requires a Windows host")
	}
	cfg := m.Config()
	if mode == "" {
		mode = cfg.TileMode
	}
	mons := EnumMonitors()
	var targetMon Monitor
	for _, mon := range mons {
		if mon.Primary {
			targetMon = mon
			break
		}
	}
	if targetMon.WorkArea.Empty() && len(mons) > 0 {
		targetMon = mons[0]
	}
	wins := EnumWindows()
	plan := PlanTile(targetMon.WorkArea, wins, mode, cfg.TileGapPx)
	if len(plan) == 0 {
		return 0, nil
	}
	if err := ApplyTilePlan(plan); err != nil {
		return 0, err
	}
	return len(plan), nil
}

// FormatBytes formats a byte count cleanly for CLI and UI tables.
func FormatBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
