// Package winshell implements GoDeep's Windows 11 shell upgrades while keeping
// all logic and persistent state in Go + godeep.db (skill: one-app).
//
// Portable algorithms (window tiling, launcher ranking, NTFS $MFT parsing,
// disk-usage aggregation, EcoQoS policy, transactional journal, and 15-minute
// Try Mode state machine) compile and pass race-detector tests on every target
// including GOOS=godeep GOARCH=arm64. Real Win32/NT/DWM/Core Audio/MFT/Hook
// bindings live behind //go:build windows && !godeep files in this package.
package winshell

import "time"

// Rect is an integer screen rectangle in virtual desktop pixel coordinates.
type Rect struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

func (r Rect) Width() int  { return r.Right - r.Left }
func (r Rect) Height() int { return r.Bottom - r.Top }
func (r Rect) Empty() bool { return r.Width() <= 0 || r.Height() <= 0 }

// Inset returns r shrunk inward by the given margins.
func (r Rect) Inset(left, top, right, bottom int) Rect {
	return Rect{
		Left:   r.Left + left,
		Top:    r.Top + top,
		Right:  r.Right - right,
		Bottom: r.Bottom - bottom,
	}
}

// Monitor describes a physical display and its usable work area.
type Monitor struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Primary  bool   `json:"primary"`
	Bounds   Rect   `json:"bounds"`
	WorkArea Rect   `json:"work_area"`
	DPI      int    `json:"dpi"`
	Refresh  int    `json:"refresh_hz"`
}

// WindowInfo describes a top-level Windows desktop window.
type WindowInfo struct {
	HWND          uintptr `json:"hwnd"`
	PID           uint32  `json:"pid"`
	Title         string  `json:"title"`
	ClassName     string  `json:"class_name"`
	ProcessName   string  `json:"process_name"`
	Bounds        Rect    `json:"bounds"`
	ExtendedFrame Rect    `json:"extended_frame"` // DWMWA_EXTENDED_FRAME_BOUNDS (excludes Win11 invisible border)
	MonitorID     string  `json:"monitor_id"`
	Minimized     bool    `json:"minimized"`
	Maximized     bool    `json:"maximized"`
	Cloaked       bool    `json:"cloaked"`
	ToolWindow    bool    `json:"tool_window"`
	Foreground    bool    `json:"foreground"`
	AlwaysOnTop   bool    `json:"always_on_top"`
}

// TileMode selects how windows are arranged on a monitor.
type TileMode string

const (
	TileDwindle TileMode = "dwindle"
	TileMaster  TileMode = "master"
	TileGrid    TileMode = "grid"
)

// SnapZone selects a directional half/quarter/full snap region.
type SnapZone string

const (
	SnapLeft        SnapZone = "left"
	SnapRight       SnapZone = "right"
	SnapTop         SnapZone = "top"
	SnapBottom      SnapZone = "bottom"
	SnapTopLeft     SnapZone = "tl"
	SnapTopRight    SnapZone = "tr"
	SnapBottomLeft  SnapZone = "bl"
	SnapBottomRight SnapZone = "br"
	SnapMaximize    SnapZone = "max"
)

// TileTarget is one window's planned destination rectangle.
type TileTarget struct {
	HWND        uintptr `json:"hwnd"`
	Title       string  `json:"title"`
	ProcessName string  `json:"process_name"`
	Rect        Rect    `json:"rect"` // adjusted for DWM invisible frame border
}

// FullscreenKind mirrors Windows SHQueryUserNotificationState values.
type FullscreenKind string

const (
	FullscreenNone      FullscreenKind = "none"
	FullscreenBusy      FullscreenKind = "busy"          // QUNS_BUSY (DX12/Vulkan/FSO/video/F11)
	FullscreenExclusive FullscreenKind = "d3d_exclusive" // QUNS_RUNNING_D3D_FULL_SCREEN
	FullscreenPresent   FullscreenKind = "presentation"  // QUNS_PRESENTATION_MODE
)

// FullscreenState reports whether overlays and SPI_SETWORKAREA should pause.
type FullscreenState struct {
	Kind       FullscreenKind `json:"kind"`
	WindowName string         `json:"window_name,omitempty"`
	Suppress   bool           `json:"suppress"`
}

// ProcessInfo describes a host OS process for Task Manager & EcoQoS.
type ProcessInfo struct {
	PID           uint32  `json:"pid"`
	PPID          uint32  `json:"ppid"`
	Name          string  `json:"name"`
	Path          string  `json:"path,omitempty"`
	WorkingSetMB  float64 `json:"working_set_mb"`
	PrivateMB     float64 `json:"private_mb"`
	Threads       uint32  `json:"threads"`
	CPUTimeSec    float64 `json:"cpu_time_sec"`
	EcoQoS        bool    `json:"eco_qos"`
	MinimizedOnly bool    `json:"minimized_only"`
	Protected     bool    `json:"protected"`
}

// SystemPerf summarizes host CPU, RAM, battery, and drive health.
type SystemPerf struct {
	TotalRAMMB   uint64      `json:"total_ram_mb"`
	AvailRAMMB   uint64      `json:"avail_ram_mb"`
	RAMUsedPct   int         `json:"ram_used_pct"`
	BatteryPct   int         `json:"battery_pct"` // -1 if desktop/no battery
	OnACPower    bool        `json:"on_ac_power"`
	Charging     bool        `json:"charging"`
	ProcessCount int         `json:"process_count"`
	Drives       []DriveInfo `json:"drives,omitempty"`
}

// DriveInfo describes one mounted host drive.
type DriveInfo struct {
	Root    string  `json:"root"`
	Label   string  `json:"label,omitempty"`
	FS      string  `json:"fs,omitempty"`
	TotalGB float64 `json:"total_gb"`
	FreeGB  float64 `json:"free_gb"`
	UsedPct int     `json:"used_pct"`
}

// StartupEntry is a logon startup program from HKCU/HKLM Run keys.
type StartupEntry struct {
	Scope   string `json:"scope"` // HKCU or HKLM
	Name    string `json:"name"`
	Command string `json:"command"`
	Enabled bool   `json:"enabled"`
}

// BootDiagnostic summarizes a Windows boot event from Diagnostics-Performance.
type BootDiagnostic struct {
	Time         string `json:"time"`
	EventID      int    `json:"event_id"`
	BootTimeMs   int    `json:"boot_time_ms"`
	MainPathMs   int    `json:"main_path_ms"`
	PostBootMs   int    `json:"post_boot_ms"`
	Summary      string `json:"summary"`
}

// FileEntry is an indexed host file from NTFS $MFT or parallel scan.
type FileEntry struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Dir       string `json:"dir"`
	Ext       string `json:"ext"`
	Size      int64  `json:"size"`
	IsDir     bool   `json:"is_dir"`
	RecordNum uint64 `json:"record_num,omitempty"`
}

// DiskEntry is an aggregated folder or file row for Disk Usage analysis.
type DiskEntry struct {
	Path      string  `json:"path"`
	Name      string  `json:"name"`
	Bytes     int64   `json:"bytes"`
	Files     int64   `json:"files"`
	Percent   float64 `json:"percent"`
	IsDir     bool    `json:"is_dir"`
}

// DiskReport summarizes a disk-usage scan.
type DiskReport struct {
	Root       string      `json:"root"`
	Method     string      `json:"method"` // "ntfs-mft" or "win32-walk"
	TotalBytes int64       `json:"total_bytes"`
	TotalFiles int64       `json:"total_files"`
	ElapsedMs  int64       `json:"elapsed_ms"`
	Warnings   []string    `json:"warnings,omitempty"`
	TopDirs    []DiskEntry `json:"top_dirs"`
	TopFiles   []DiskEntry `json:"top_files"`
}

// RecycleItem describes an entry in Windows $Recycle.Bin.
type RecycleItem struct {
	OriginalPath string `json:"original_path"`
	MetaFile     string `json:"meta_file"`
	SizeBytes    int64  `json:"size_bytes"`
	DeletedAt    string `json:"deleted_at"`
}

// AudioState captures master output volume & mute status.
type AudioState struct {
	Available  bool   `json:"available"`
	VolumePct  int    `json:"volume_pct"`
	Muted      bool   `json:"muted"`
	DeviceName string `json:"device_name,omitempty"`
	Note       string `json:"note,omitempty"`
}

// InstalledApp describes a Start Menu shortcut or installed Windows app.
type InstalledApp struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Source string `json:"source"` // "startmenu" or "uninstall"
}

// LauncherHit is a ranked row in the Alt+Space / Win+Space Command Launcher.
type LauncherHit struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "calc", "cmd", "app", "file", "view", "kill"
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Action   string `json:"action"`
	Score    int    `json:"score"`
}

// BarEdge selects where GoDeep's shell bar docks.
type BarEdge string

const (
	BarTop    BarEdge = "top"
	BarBottom BarEdge = "bottom"
	BarDock   BarEdge = "dock"
)

// ShellConfig persists all GoDeep WinShell preferences in godeep.db.
type ShellConfig struct {
	BarEnabled      bool     `json:"bar_enabled"`
	BarEdge         BarEdge  `json:"bar_edge"`
	BarHeightPx     int      `json:"bar_height_px"`
	NativeDesktop   bool     `json:"native_desktop"` // keep explorer.exe desktop alive (Win11 24H2+ safe)
	HideStockBar    bool     `json:"hide_stock_bar"`
	AutoTile        bool     `json:"auto_tile"`
	TileMode        TileMode `json:"tile_mode"`
	TileGapPx       int      `json:"tile_gap_px"`
	QuietMinimized  bool     `json:"quiet_minimized"` // apply EcoQoS to minimized apps
	NightLightOn    bool     `json:"night_light_on"`
	NightLightWarm  int      `json:"night_light_warm"` // 0..100
	HotkeysEnabled  bool     `json:"hotkeys_enabled"`
	ClipSyncEnabled bool     `json:"clip_sync_enabled"`
	ExcludeDirs     []string `json:"exclude_dirs,omitempty"`
}

// DefaultShellConfig returns safe, non-destructive Win11 defaults.
func DefaultShellConfig() ShellConfig {
	return ShellConfig{
		BarEnabled:      false,
		BarEdge:         BarTop,
		BarHeightPx:     38,
		NativeDesktop:   true, // always keep Explorer desktop alive by default
		HideStockBar:    false,
		AutoTile:        false,
		TileMode:        TileDwindle,
		TileGapPx:       8,
		QuietMinimized:  false,
		NightLightOn:    false,
		NightLightWarm:  35,
		HotkeysEnabled:  true,
		ClipSyncEnabled: true,
		ExcludeDirs:     []string{"node_modules", ".git", "target", "$Recycle.Bin", "System Volume Information"},
	}
}

// TryModeState tracks a time-boxed non-destructive Try Mode session.
type TryModeState struct {
	Active       bool      `json:"active"`
	StartedAt    time.Time `json:"started_at,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	DurationMin  int       `json:"duration_min"`
	HidStockBar  bool      `json:"hid_stock_bar"`
	BarEdge      BarEdge   `json:"bar_edge"`
	RestoreNote  string    `json:"restore_note,omitempty"`
}

// Remaining returns how much Try Mode time is left at now.
func (t TryModeState) Remaining(now time.Time) time.Duration {
	if !t.Active || t.ExpiresAt.IsZero() {
		return 0
	}
	d := t.ExpiresAt.Sub(now)
	if d < 0 {
		return 0
	}
	return d
}

// StatusSnapshot is a full live summary returned by `winshell status` and UI views.
type StatusSnapshot struct {
	Supported      bool            `json:"supported"`
	Platform       string          `json:"platform"`
	Config         ShellConfig     `json:"config"`
	TryMode        TryModeState    `json:"try_mode"`
	Fullscreen     FullscreenState `json:"fullscreen"`
	Perf           SystemPerf      `json:"perf"`
	Audio          AudioState      `json:"audio"`
	Monitors       []Monitor       `json:"monitors"`
	WindowCount    int             `json:"window_count"`
	EcoActiveCount int             `json:"eco_active_count"`
	IndexedFiles   int             `json:"indexed_files"`
	IndexMethod    string          `json:"index_method"`
	JournalCount   int             `json:"journal_count"`
	HooksRunning   bool            `json:"hooks_running"`
}
