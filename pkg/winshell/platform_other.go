//go:build !windows || godeep

package winshell

import (
	"context"
	"errors"
	"runtime"
)

var errNotWindows = errors.New("winshell: host OS operation requires Windows (current target: " + runtime.GOOS + "/" + runtime.GOARCH + ")")

func IsWindowsHost() bool { return false }

func EnumMonitors() []Monitor                     { return nil }
func EnumWindows() []WindowInfo                   { return nil }
func ApplyTilePlan(_ []TileTarget) error          { return errNotWindows }
func RestoreTilePlacements() error                { return nil }
func SnapForegroundWindow(_ SnapZone, _ int) error { return errNotWindows }
func FocusWindow(_ uintptr) error                 { return errNotWindows }
func ToggleAlwaysOnTop(_ uintptr) (bool, error)   { return false, errNotWindows }
func QueryFullscreenState() FullscreenState       { return FullscreenState{Kind: FullscreenNone} }

func ListProcesses() []ProcessInfo                     { return nil }
func SetProcessEcoQoS(_ uint32, _ bool) error          { return errNotWindows }
func KillProcess(_ uint32) error                       { return errNotWindows }
func QuerySystemPerf() SystemPerf                      { return SystemPerf{BatteryPct: -1} }
func ReadStartupEntries() []StartupEntry               { return nil }
func ReadBootDiagnostics(_ int) []BootDiagnostic       { return nil }

func IndexFiles(_ context.Context, _ string, _ []string, _ int) ([]FileEntry, string, error) {
	return nil, "unsupported", errNotWindows
}
func ScanDiskUsage(_ context.Context, _ string, _ int) (DiskReport, error) {
	return DiskReport{}, errNotWindows
}
func ReadRecycleBin() []RecycleItem               { return nil }
func DiscoverInstalledApps() []InstalledApp       { return nil }
func LaunchTarget(_ string) error                 { return errNotWindows }

func HideStockTaskbar(_ context.Context, _ *Journal) error                        { return errNotWindows }
func RestoreStockTaskbar() error                                                  { return nil }
func ReserveMonitorWorkArea(_ context.Context, _ *Journal, _ Monitor, _ BarEdge, _ int) error {
	return errNotWindows
}
func RestoreWorkAreas() error                                                     { return nil }
func SetIFEORedirect(_ context.Context, _ *Journal, _, _ string, _ bool) error    { return errNotWindows }
func RollbackJournal(_ context.Context, _ *Journal, _ string) (int, []string, error) {
	return 0, nil, errNotWindows
}

func GetAudioState() AudioState                   { return AudioState{Note: errNotWindows.Error()} }
func SetMasterVolume(_ int) error                 { return errNotWindows }
func ToggleMute() (bool, error)                   { return false, errNotWindows }
func SetNightLight(_ bool, _ int) error           { return errNotWindows }

func ReadClipboardText() (string, error)          { return "", errNotWindows }
func WriteClipboardText(_ string) error           { return errNotWindows }

func (m *Manager) StartHostHooks(_ context.Context) error { return errNotWindows }
func (m *Manager) StopHostHooks()                         {}
