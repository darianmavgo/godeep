//go:build windows && !godeep

package winshell

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")

	procEnumDisplayMonitors        = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	procMonitorFromWindow          = user32.NewProc("MonitorFromWindow")
	procEnumWindows                = user32.NewProc("EnumWindows")
	procIsWindowVisible            = user32.NewProc("IsWindowVisible")
	procIsIconic                   = user32.NewProc("IsIconic")
	procIsZoomed                   = user32.NewProc("IsZoomed")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetWindowTextW             = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW       = user32.NewProc("GetWindowTextLengthW")
	procGetClassNameW              = user32.NewProc("GetClassNameW")
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procGetWindowPlacement         = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement         = user32.NewProc("SetWindowPlacement")
	procBeginDeferWindowPos        = user32.NewProc("BeginDeferWindowPos")
	procDeferWindowPos             = user32.NewProc("DeferWindowPos")
	procEndDeferWindowPos          = user32.NewProc("EndDeferWindowPos")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procSendMessageTimeoutW        = user32.NewProc("SendMessageTimeoutW")
	procPostMessageW               = user32.NewProc("PostMessageW")
	procSystemParametersInfoW      = user32.NewProc("SystemParametersInfoW")
	procFindWindowW                = user32.NewProc("FindWindowW")
	procFindWindowExW              = user32.NewProc("FindWindowExW")
	procGetWindow                  = user32.NewProc("GetWindow")
	procEnumDisplaySettingsW       = user32.NewProc("EnumDisplaySettingsW")
	procDwmGetWindowAttribute      = dwmapi.NewProc("DwmGetWindowAttribute")
	procSHQueryUserNotificationSt  = shell32.NewProc("SHQueryUserNotificationState")
	procShellExecuteW              = shell32.NewProc("ShellExecuteW")
	procGetDC                      = user32.NewProc("GetDC")
	procReleaseDC                  = user32.NewProc("ReleaseDC")
)

const (
	gwlExStyle = ^uintptr(19) // GWL_EXSTYLE (-20)

	wsExToolWindow = 0x00000080
	wsExTopMost    = 0x00000008

	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14

	swHide    = 0
	swRestore = 9
	swShow    = 5

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpAsyncWindow  = 0x4000
	hwndTopMost     = ^uintptr(0)     // (HWND)-1
	hwndNoTopMost   = ^uintptr(0) - 1 // (HWND)-2

	monitorDefaultToNearest = 2
	monitorInfoFPrimary     = 1

	qunsBusy               = 2
	qunsRunningD3DFullScr  = 3
	qunsPresentationMode   = 4
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

func (r winRect) toRect() Rect {
	return Rect{Left: int(r.Left), Top: int(r.Top), Right: int(r.Right), Bottom: int(r.Bottom)}
}

type monitorInfoExW struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
	SzDevice  [32]uint16
}

type winPoint struct {
	X, Y int32
}

type windowPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    winPoint
	PtMaxPosition    winPoint
	RcNormalPosition winRect
}

var (
	savedPlaceMu sync.Mutex
	savedPlaces  = make(map[uintptr]windowPlacement)

	// Windows limits Go's syscall.NewCallback to 2,000 permanent slots for the
	// lifetime of a process. Compile each Win32 callback thunk once and reuse it.
	enumMonMu   sync.Mutex
	enumMonOut  []Monitor
	enumMonCB   = sync.OnceValue(func() uintptr { return syscall.NewCallback(enumMonitorsProc) })
	enumWinMu   sync.Mutex
	enumWinFG   uintptr
	enumWinOut  []WindowInfo
	enumWinCB   = sync.OnceValue(func() uintptr { return syscall.NewCallback(enumWindowsProc) })
)

// IsWindowsHost returns true on real Windows builds.
func IsWindowsHost() bool { return true }

func enumMonitorsProc(hMon uintptr, _ uintptr, _ *winRect, _ uintptr) uintptr {
	var mi monitorInfoExW
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	ret, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	if ret != 0 {
		name := windows.UTF16ToString(mi.SzDevice[:])
		enumMonOut = append(enumMonOut, Monitor{
			ID:       name,
			Name:     name,
			Primary:  (mi.DwFlags & monitorInfoFPrimary) != 0,
			Bounds:   mi.RcMonitor.toRect(),
			WorkArea: mi.RcWork.toRect(),
			DPI:      96,
		})
	}
	return 1
}

// EnumMonitors enumerates active Windows display monitors and their work areas.
func EnumMonitors() []Monitor {
	enumMonMu.Lock()
	defer enumMonMu.Unlock()
	enumMonOut = nil
	procEnumDisplayMonitors.Call(0, 0, enumMonCB(), 0)
	out := enumMonOut
	enumMonOut = nil
	return out
}

func enumWindowsProc(hwnd uintptr, _ uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	tlen, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if tlen == 0 {
		return 1
	}
	tbuf := make([]uint16, tlen+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&tbuf[0])), uintptr(len(tbuf)))
	title := windows.UTF16ToString(tbuf)

	var cbuf [128]uint16
	procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&cbuf[0])), uintptr(len(cbuf)))
	cls := windows.UTF16ToString(cbuf[:])

	var rc winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

	var ext winRect
	hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&ext)), unsafe.Sizeof(ext))
	if hr != 0 {
		ext = rc
	}

	var cloaked uint32
	procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))

	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	iconic, _, _ := procIsIconic.Call(hwnd)
	zoomed, _, _ := procIsZoomed.Call(hwnd)

	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	monName := ""
	if hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest); hMon != 0 {
		var mi monitorInfoExW
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			monName = windows.UTF16ToString(mi.SzDevice[:])
		}
	}

	enumWinOut = append(enumWinOut, WindowInfo{
		HWND:          hwnd,
		PID:           pid,
		Title:         title,
		ClassName:     cls,
		ProcessName:   processBaseName(pid),
		Bounds:        rc.toRect(),
		ExtendedFrame: ext.toRect(),
		MonitorID:     monName,
		Minimized:     iconic != 0,
		Maximized:     zoomed != 0,
		Cloaked:       cloaked != 0,
		ToolWindow:    (exStyle & wsExToolWindow) != 0,
		Foreground:    hwnd == enumWinFG,
		AlwaysOnTop:   (exStyle & wsExTopMost) != 0,
	})
	return 1
}

// EnumWindows enumerates visible top-level desktop windows along with their
// DWMWA_EXTENDED_FRAME_BOUNDS and DWMWA_CLOAKED status.
func EnumWindows() []WindowInfo {
	enumWinMu.Lock()
	defer enumWinMu.Unlock()
	enumWinFG, _, _ = procGetForegroundWindow.Call()
	enumWinOut = nil
	procEnumWindows.Call(enumWinCB(), 0)
	out := enumWinOut
	enumWinOut = nil
	return out
}

func processBaseName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [windows.MAX_PATH]uint16
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil || n == 0 {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:n]))
}

// ApplyTilePlan saves original WINDOWPLACEMENT for every tiled window and moves
// them in a single BeginDeferWindowPos batch (with async SetWindowPos fallback).
func ApplyTilePlan(targets []TileTarget) error {
	if len(targets) == 0 {
		return nil
	}
	savedPlaceMu.Lock()
	for _, t := range targets {
		if _, exists := savedPlaces[t.HWND]; !exists {
			var wp windowPlacement
			wp.Length = uint32(unsafe.Sizeof(wp))
			if r, _, _ := procGetWindowPlacement.Call(t.HWND, uintptr(unsafe.Pointer(&wp))); r != 0 {
				savedPlaces[t.HWND] = wp
			}
		}
		// Un-maximize so SetWindowPos/DeferWindowPos can resize freely.
		if z, _, _ := procIsZoomed.Call(t.HWND); z != 0 {
			procShowWindow.Call(t.HWND, swRestore)
		}
	}
	savedPlaceMu.Unlock()

	hdwp, _, _ := procBeginDeferWindowPos.Call(uintptr(len(targets)))
	if hdwp != 0 {
		ok := true
		for _, t := range targets {
			next, _, _ := procDeferWindowPos.Call(
				hdwp,
				t.HWND,
				0,
				uintptr(t.Rect.Left),
				uintptr(t.Rect.Top),
				uintptr(t.Rect.Width()),
				uintptr(t.Rect.Height()),
				swpNoZOrder|swpNoActivate,
			)
			if next == 0 {
				ok = false
				break
			}
			hdwp = next
		}
		if ok {
			if r, _, _ := procEndDeferWindowPos.Call(hdwp); r != 0 {
				return nil
			}
		}
	}

	// Fallback: async SetWindowPos per window so one hung/UIPI window never stalls the rest.
	for _, t := range targets {
		procSetWindowPos.Call(
			t.HWND,
			0,
			uintptr(t.Rect.Left),
			uintptr(t.Rect.Top),
			uintptr(t.Rect.Width()),
			uintptr(t.Rect.Height()),
			swpNoZOrder|swpNoActivate|swpAsyncWindow,
		)
	}
	return nil
}

// RestoreTilePlacements returns every tiled window to its saved placement.
func RestoreTilePlacements() error {
	savedPlaceMu.Lock()
	copyMap := savedPlaces
	savedPlaces = make(map[uintptr]windowPlacement)
	savedPlaceMu.Unlock()

	for hwnd, wp := range copyMap {
		p := wp
		procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	}
	return nil
}

// SnapForegroundWindow snaps the currently focused window into zone on its monitor.
func SnapForegroundWindow(zone SnapZone, gapPx int) error {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return fmt.Errorf("winshell: no foreground window")
	}
	var targetWin WindowInfo
	for _, w := range EnumWindows() {
		if w.HWND == fg {
			targetWin = w
			break
		}
	}
	if targetWin.HWND == 0 {
		return fmt.Errorf("winshell: foreground window is not snap-eligible")
	}
	var mon Monitor
	for _, m := range EnumMonitors() {
		if m.ID == targetWin.MonitorID || (mon.WorkArea.Empty() && m.Primary) {
			mon = m
			if m.ID == targetWin.MonitorID {
				break
			}
		}
	}
	if mon.WorkArea.Empty() {
		return fmt.Errorf("winshell: could not resolve monitor work area")
	}
	dest := PlanSnap(mon.WorkArea, targetWin, zone, gapPx)
	return ApplyTilePlan([]TileTarget{{
		HWND:        targetWin.HWND,
		Title:       targetWin.Title,
		ProcessName: targetWin.ProcessName,
		Rect:        dest,
	}})
}

// FocusWindow brings hwnd to the foreground, restoring it if minimized.
func FocusWindow(hwnd uintptr) error {
	if hwnd == 0 {
		return fmt.Errorf("winshell: invalid hwnd")
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	procSetForegroundWindow.Call(hwnd)
	return nil
}

// ToggleAlwaysOnTop toggles WS_EX_TOPMOST on hwnd (or foreground if hwnd == 0).
func ToggleAlwaysOnTop(hwnd uintptr) (bool, error) {
	if hwnd == 0 {
		hwnd, _, _ = procGetForegroundWindow.Call()
	}
	if hwnd == 0 {
		return false, fmt.Errorf("winshell: no target window")
	}
	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	wantTop := (exStyle & wsExTopMost) == 0
	insertAfter := hwndNoTopMost
	if wantTop {
		insertAfter = hwndTopMost
	}
	r, _, err := procSetWindowPos.Call(hwnd, insertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	if r == 0 {
		return false, fmt.Errorf("SetWindowPos topmost: %w", err)
	}
	return wantTop, nil
}

// QueryFullscreenState polls SHQueryUserNotificationState so overlays and
// SPI_SETWORKAREA pause conservatively during games, fullscreen video, or F11.
func QueryFullscreenState() FullscreenState {
	var state uint32
	hr, _, _ := procSHQueryUserNotificationSt.Call(uintptr(unsafe.Pointer(&state)))
	if hr != 0 {
		return FullscreenState{Kind: FullscreenNone}
	}
	fgName := ""
	if fg, _, _ := procGetForegroundWindow.Call(); fg != 0 {
		var buf [128]uint16
		procGetWindowTextW.Call(fg, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		fgName = strings.TrimSpace(windows.UTF16ToString(buf[:]))
	}
	switch state {
	case qunsRunningD3DFullScr:
		return FullscreenState{Kind: FullscreenExclusive, WindowName: fgName, Suppress: true}
	case qunsBusy:
		return FullscreenState{Kind: FullscreenBusy, WindowName: fgName, Suppress: true}
	case qunsPresentationMode:
		return FullscreenState{Kind: FullscreenPresent, WindowName: fgName, Suppress: true}
	default:
		return FullscreenState{Kind: FullscreenNone, WindowName: fgName, Suppress: false}
	}
}
