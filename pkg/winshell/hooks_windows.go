//go:build windows && !godeep

package winshell

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procRegisterHotKey             = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey           = user32.NewProc("UnregisterHotKey")
	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procAddClipboardFormatListener = user32.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatList  = user32.NewProc("RemoveClipboardFormatListener")
	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmHotKey          = 0x0312
	wmClipboardUpdate = 0x031D
	wmUserStopHooks   = 0x0400 + 91

	modAlt      = 0x0001
	modCtrl     = 0x0002
	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000

	vkSpace = 0x20
	vkLeft  = 0x25
	vkUp    = 0x26
	vkRight = 0x27
	vkDown  = 0x28

	hkLauncher  = 1
	hkClipHist  = 2
	hkQuick     = 3
	hkTile      = 4
	hkTopMost   = 5
	hkSnapLeft  = 6
	hkSnapRight = 7
	hkSnapTop   = 8
	hkSnapBot   = 9
)

type hotkeySpec struct {
	id     uintptr
	mods   uintptr
	vk     uintptr
	action string
}

// registeredHotkeys uses kernel-managed RegisterHotKey instead of WH_KEYBOARD_LL:
// - Windows tracks real physical modifier state in win32k, so modifiers can NEVER
//   get stuck across Alt+Tab / UAC / lock screens and normal keys like Space can
//   NEVER be swallowed.
// - Zero CPU overhead on regular typing (no global low-level hook).
// - If another shell/app already owns a chord (e.g. WinRust Alt+Space), registration
//   of that chord simply fails softly without interfering.
var registeredHotkeys = []hotkeySpec{
	{id: hkLauncher, mods: modAlt | modNoRepeat, vk: vkSpace, action: "surface:toggle:launcher"},
	{id: hkClipHist, mods: modWin | modShift | modNoRepeat, vk: 'V', action: "surface:toggle:cliphist"},
	{id: hkQuick, mods: modWin | modAlt | modNoRepeat, vk: 'Q', action: "surface:toggle:quick"},
	{id: hkTile, mods: modWin | modAlt | modNoRepeat, vk: 'Y', action: "tile:dwindle"},
	{id: hkTopMost, mods: modWin | modAlt | modNoRepeat, vk: 'T', action: "window:topmost"},
	{id: hkSnapLeft, mods: modWin | modAlt | modNoRepeat, vk: vkLeft, action: "snap:left"},
	{id: hkSnapRight, mods: modWin | modAlt | modNoRepeat, vk: vkRight, action: "snap:right"},
	{id: hkSnapTop, mods: modWin | modAlt | modNoRepeat, vk: vkUp, action: "snap:top"},
	{id: hkSnapBot, mods: modWin | modAlt | modNoRepeat, vk: vkDown, action: "snap:bottom"},
}

type hookWndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type hookMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

var (
	hookMu             sync.Mutex
	hookHwnd           uintptr
	hookStopCh         chan struct{}
	hookEventCh        = make(chan string, 64)
	shellHookWndProcCB = sync.OnceValue(func() uintptr { return syscall.NewCallback(shellHookWndProc) })
)

// StartHostHooks starts a dedicated locked OS thread running:
//  1. Kernel-managed RegisterHotKey chords (WM_HOTKEY — zero keystroke interception,
//     impossible to get stuck modifiers or break Space/typing)
//  2. AddClipboardFormatListener (live Windows clipboard -> GoDeep cliphist sync)
//  3. Periodic EcoQoS worker when QuietMinimized is enabled.
func (m *Manager) StartHostHooks(ctx context.Context) error {
	hookMu.Lock()
	if hookHwnd != 0 {
		hookMu.Unlock()
		return nil
	}
	stopCh := make(chan struct{})
	hookStopCh = stopCh
	hookMu.Unlock()

	m.mu.Lock()
	m.hooksRunning = true
	m.mu.Unlock()

	// Dispatch worker: executes actions off the Win32 message thread.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case act := <-hookEventCh:
				m.handleHookAction(ctx, act)
			}
		}
	}()

	// Periodic EcoQoS background worker (runs only when user enables QuietMinimized).
	go func() {
		t := time.NewTicker(4 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-t.C:
				if m.Config().QuietMinimized {
					m.ApplyEcoPass()
				}
			}
		}
	}()

	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		m.runHookPump(ready)
	}()
	<-ready

	go func() {
		select {
		case <-ctx.Done():
			m.StopHostHooks()
		case <-stopCh:
		}
	}()
	return nil
}

// StopHostHooks cleanly unregisters all RegisterHotKey bindings and stops the pump.
func (m *Manager) StopHostHooks() {
	hookMu.Lock()
	hwnd := hookHwnd
	stopCh := hookStopCh
	hookHwnd = 0
	hookStopCh = nil
	hookMu.Unlock()

	if stopCh != nil {
		select {
		case <-stopCh:
		default:
			close(stopCh)
		}
	}
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmUserStopHooks, 0, 0)
	}
	m.mu.Lock()
	m.hooksRunning = false
	m.mu.Unlock()
}

func (m *Manager) runHookPump(ready chan<- struct{}) {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := windows.UTF16PtrFromString("GoDeepWinShellHookClass")

	wc := hookWndClassExW{
		CbSize:        uint32(unsafe.Sizeof(hookWndClassExW{})),
		LpfnWndProc:   shellHookWndProcCB(),
		HInstance:     hInst,
		LpszClassName: clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	// HWND_MESSAGE (-3) message-only window for WM_HOTKEY and WM_CLIPBOARDUPDATE.
	hwndMsgOnly := ^uintptr(2)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		0, 0, 0, 0, 0, 0,
		hwndMsgOnly, 0, hInst, 0,
	)

	hookMu.Lock()
	hookHwnd = hwnd
	hookMu.Unlock()

	var activeIDs []uintptr
	if hwnd != 0 {
		procAddClipboardFormatListener.Call(hwnd)
		if m.Config().HotkeysEnabled {
			for _, hk := range registeredHotkeys {
				if r, _, _ := procRegisterHotKey.Call(hwnd, hk.id, hk.mods, hk.vk); r != 0 {
					activeIDs = append(activeIDs, hk.id)
				}
			}
		}
	}
	close(ready)

	var msg hookMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	if hwnd != 0 {
		for _, id := range activeIDs {
			procUnregisterHotKey.Call(hwnd, id)
		}
		procRemoveClipboardFormatList.Call(hwnd)
		procDestroyWindow.Call(hwnd)
	}
}

func actionForHotkeyID(id uintptr) string {
	for _, hk := range registeredHotkeys {
		if hk.id == id {
			return hk.action
		}
	}
	return ""
}

func shellHookWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmHotKey:
		if act := actionForHotkeyID(wParam); act != "" {
			select {
			case hookEventCh <- act:
			default:
			}
		}
		return 0
	case wmClipboardUpdate:
		select {
		case hookEventCh <- "clip:changed":
		default:
		}
		return 0
	case wmUserStopHooks:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func (m *Manager) handleHookAction(ctx context.Context, act string) {
	switch act {
	case "clip:changed":
		if !m.Config().ClipSyncEnabled {
			return
		}
		if txt, err := ReadClipboardText(); err == nil && txt != "" {
			m.mu.RLock()
			fn := m.onClipText
			m.mu.RUnlock()
			if fn != nil {
				fn(txt)
			}
		}
	case "tile:dwindle":
		_, _ = m.TileCurrentMonitor(m.Config().TileMode)
	case "window:topmost":
		_, _ = ToggleAlwaysOnTop(0)
	case "snap:left":
		_ = SnapForegroundWindow(SnapLeft, m.Config().TileGapPx)
	case "snap:right":
		_ = SnapForegroundWindow(SnapRight, m.Config().TileGapPx)
	case "snap:top":
		_ = SnapForegroundWindow(SnapTop, m.Config().TileGapPx)
	case "snap:bottom":
		_ = SnapForegroundWindow(SnapBottom, m.Config().TileGapPx)
	default:
		m.emit(act)
	}
}
