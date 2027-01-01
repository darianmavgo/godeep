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
	procSetWindowsHookExW          = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx        = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx             = user32.NewProc("CallNextHookEx")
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
	procRtlMoveMemoryHook          = kernel32.NewProc("RtlMoveMemory")
)

const (
	whKeyboardLL      = 13
	wmKeyDown         = 0x0100
	wmKeyUp           = 0x0101
	wmSysKeyDown      = 0x0104
	wmSysKeyUp        = 0x0105
	wmClipboardUpdate = 0x031D
	wmUserStopHooks   = 0x0400 + 91

	llkhfInjected = 0x00000010

	vkSpace  = 0x20
	vkLeft   = 0x25
	vkUp     = 0x26
	vkRight  = 0x27
	vkDown   = 0x28
	vkLShift = 0xA0
	vkRShift = 0xA1
	vkLCtrl  = 0xA2
	vkRCtrl  = 0xA3
	vkLAlt   = 0xA4
	vkRAlt   = 0xA5
	vkLWin   = 0x5B
	vkRWin   = 0x5C
)

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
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
	hookMu       sync.Mutex
	hookHwnd     uintptr
	hookStopCh   chan struct{}
	hookEventCh  = make(chan string, 64)
	modShiftDown bool
	modCtrlDown  bool
	modAltDown   bool
	modWinDown   bool

	shellHookWndProcCB     = sync.OnceValue(func() uintptr { return syscall.NewCallback(shellHookWndProc) })
	lowLevelKeyboardProcCB = sync.OnceValue(func() uintptr { return syscall.NewCallback(lowLevelKeyboardProc) })
)

// StartHostHooks starts a dedicated locked OS thread running:
//  1. Non-blocking WH_KEYBOARD_LL (zero I/O, zero locks, buffered try-send so
//     Windows' 1000ms LowLevelHooksTimeout is never triggered)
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

	// Dispatch worker: executes actions off the hook thread.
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

// StopHostHooks cleanly unhooks WH_KEYBOARD_LL and shuts down the message pump.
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

	// HWND_MESSAGE (-3) message-only window for clipboard listener & clean stop.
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

	if hwnd != 0 {
		procAddClipboardFormatListener.Call(hwnd)
	}

	var hHook uintptr
	if m.Config().HotkeysEnabled {
		hHook, _, _ = procSetWindowsHookExW.Call(whKeyboardLL, lowLevelKeyboardProcCB(), hInst, 0)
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

	if hHook != 0 {
		procUnhookWindowsHookEx.Call(hHook)
	}
	if hwnd != 0 {
		procRemoveClipboardFormatList.Call(hwnd)
		procDestroyWindow.Call(hwnd)
	}
}

// lowLevelKeyboardProc runs on the OS hook thread: ZERO locks, ZERO I/O,
// ZERO SendInput — only tracks modifier booleans and non-blocking channel send.
func lowLevelKeyboardProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		var kb kbdLLHookStruct
		procRtlMoveMemoryHook.Call(uintptr(unsafe.Pointer(&kb)), lParam, unsafe.Sizeof(kb))
		if (kb.Flags & llkhfInjected) == 0 {
			isDown := wParam == wmKeyDown || wParam == wmSysKeyDown
			isUp := wParam == wmKeyUp || wParam == wmSysKeyUp
			switch kb.VkCode {
			case vkLShift, vkRShift:
				if isDown {
					modShiftDown = true
				} else if isUp {
					modShiftDown = false
				}
			case vkLCtrl, vkRCtrl:
				if isDown {
					modCtrlDown = true
				} else if isUp {
					modCtrlDown = false
				}
			case vkLAlt, vkRAlt:
				if isDown {
					modAltDown = true
				} else if isUp {
					modAltDown = false
				}
			case vkLWin, vkRWin:
				if isDown {
					modWinDown = true
				} else if isUp {
					modWinDown = false
				}
			default:
				if isDown {
					if act, swallow := matchShellHotkey(kb.VkCode, modWinDown, modAltDown, modCtrlDown, modShiftDown); act != "" {
						select {
						case hookEventCh <- act:
						default:
						}
						if swallow {
							return 1
						}
					}
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

// matchShellHotkey maps global key chords to GoDeep WinShell actions without
// colliding with standard Windows editing keys.
func matchShellHotkey(vk uint32, win, alt, ctrl, shift bool) (action string, swallow bool) {
	// Alt+Space -> GoDeep Command Launcher (WinRust style)
	if alt && !win && !ctrl && !shift && vk == vkSpace {
		return "surface:toggle:launcher", true
	}
	// Win+Shift+V -> GoDeep Clipboard History & Emoji (safe alongside stock Win+V)
	if win && shift && !alt && !ctrl && vk == 'V' {
		return "surface:toggle:cliphist", true
	}
	// Win+Alt+Q -> GoDeep Quick Settings & Volume Mixer
	if win && alt && !ctrl && !shift && vk == 'Q' {
		return "surface:toggle:quick", true
	}
	// Win+Alt+Y -> Tile Current Monitor (matches WinRust tiler chord)
	if win && alt && !ctrl && !shift && vk == 'Y' {
		return "tile:dwindle", true
	}
	// Win+Alt+T -> Toggle Always-on-Top on foreground window
	if win && alt && !ctrl && !shift && vk == 'T' {
		return "window:topmost", true
	}
	// Win+Alt+Arrows -> Directional Snap
	if win && alt && !ctrl && !shift {
		switch vk {
		case vkLeft:
			return "snap:left", true
		case vkRight:
			return "snap:right", true
		case vkUp:
			return "snap:top", true
		case vkDown:
			return "snap:bottom", true
		}
	}
	return "", false
}

func shellHookWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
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
