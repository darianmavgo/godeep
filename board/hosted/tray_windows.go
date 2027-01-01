//go:build windows && !godeep

package hosted

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"godeep/kernel/proc"
	"godeep/pkg/winshell"
	"github.com/darianmavgo/hostui/hostipc"
)

var (
	shell32                 = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostMessageWTray    = user32.NewProc("PostMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procSetMenuDefaultItem  = user32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procRegisterWindowMsgW  = user32.NewProc("RegisterWindowMessageW")

	kernel32Tray         = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW = kernel32Tray.NewProc("GetModuleHandleW")
	procFreeConsole      = kernel32Tray.NewProc("FreeConsole")
)

const (
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmCommand       = 0x0111
	wmUser          = 0x0400
	wmTrayCallback  = wmUser + 42
	wmTrayStop      = wmUser + 43
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo = 0x00000001

	ninBalloonUserClick = wmUser + 5

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNonotify    = 0x0080

	cmdOpenHub         = 1001
	cmdOpenShell       = 1002
	cmdOpenSQL         = 1003
	cmdOpenFiles       = 1004
	cmdOpenFocus       = 1005
	cmdToggleAutoRun   = 1006
	cmdOpenGoShare     = 1007
	cmdOpenWinShell    = 1008
	cmdOpenLauncher    = 1009
	cmdOpenClipHist    = 1010
	cmdOpenQuick       = 1011
	cmdTileWindows     = 1012
	cmdTryBar          = 1013
	cmdRestoreTaskbar  = 1014
	cmdQuit            = 1099
)

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         winGUID
	HBalloonIcon     uintptr
}

type wndClassExW struct {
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

type winPoint struct {
	X, Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type systemTray struct {
	hub          *hostipc.UIHub
	onQuit       func()
	mu           sync.Mutex
	hwnd         uintptr
	nid          notifyIconDataW
	wmTaskbarNew uint32
	notifyPage   string
	done         chan struct{}
}

var activeTray *systemTray

func startSystemTray(hub *hostipc.UIHub, onQuit func()) *systemTray {
	t := &systemTray{
		hub:    hub,
		onQuit: onQuit,
		done:   make(chan struct{}),
	}
	activeTray = t
	ready := make(chan struct{})

	proc.Kthread("win-tray", func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(t.done)

		t.runLoop(ready)
	})
	<-ready

	// Periodically refresh hover tooltip with live kernel memory & goroutine stats.
	proc.Kthread("win-tray-tip", func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-t.done:
				return
			case <-ticker.C:
				t.refreshTooltip()
			}
		}
	})
	return t
}

func (t *systemTray) Stop() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessageWTray.Call(hwnd, wmTrayStop, 0, 0)
	}
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
}

func (t *systemTray) runLoop(ready chan<- struct{}) {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := windows.UTF16PtrFromString("GoDeepTrayWindowClass")
	winTitle, _ := windows.UTF16PtrFromString("GoDeep Background Daemon")
	taskbarStr, _ := windows.UTF16PtrFromString("TaskbarCreated")
	rMsg, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(taskbarStr)))
	t.wmTaskbarNew = uint32(rMsg)

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     hInst,
		LpszClassName: clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(winTitle)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		close(ready)
		return
	}

	t.mu.Lock()
	t.hwnd = hwnd
	t.nid = notifyIconDataW{
		CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		Hwnd:             hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            getTrayIcon(),
	}
	setTipUTF16(t.nid.SzTip[:], "GoDeep OS — Running in background")
	nidCopy := t.nid
	t.mu.Unlock()

	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nidCopy)))
	close(ready)

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	t.mu.Lock()
	delCopy := t.nid
	t.hwnd = 0
	t.mu.Unlock()
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&delCopy)))
	procDestroyWindow.Call(hwnd)
}

func (t *systemTray) refreshTooltip() {
	samples := []metrics.Sample{
		{Name: "/sched/goroutines:goroutines"},
		{Name: "/memory/classes/heap/objects:bytes"},
	}
	metrics.Read(samples)
	var gs, heap uint64
	if samples[0].Value.Kind() == metrics.KindUint64 {
		gs = samples[0].Value.Uint64()
	}
	if samples[1].Value.Kind() == metrics.KindUint64 {
		heap = samples[1].Value.Uint64()
	}
	tip := fmt.Sprintf("GoDeep OS — Running (%d goroutines · %.1f MB heap)", gs, float64(heap)/(1024*1024))

	t.mu.Lock()
	if t.hwnd == 0 {
		t.mu.Unlock()
		return
	}
	setTipUTF16(t.nid.SzTip[:], tip)
	nidCopy := t.nid
	t.mu.Unlock()
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nidCopy)))
}

// Notify displays a Windows system tray notification balloon without leaving
// nifInfo set on t.nid (so periodic tooltip updates never re-trigger it).
func (t *systemTray) Notify(title, body, page string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.hwnd == 0 {
		t.mu.Unlock()
		return
	}
	if page != "" {
		t.notifyPage = page
	}
	nidCopy := t.nid
	t.mu.Unlock()

	nidCopy.UFlags = nifInfo
	nidCopy.DwInfoFlags = niifInfo
	setTipUTF16(nidCopy.SzInfoTitle[:], title)
	setTipUTF16(nidCopy.SzInfo[:], body)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nidCopy)))
}

func setTipUTF16(dst []uint16, s string) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	clear(dst)
	if len(dst) == 0 {
		return
	}
	if len(u16) >= len(dst) {
		copy(dst[:len(dst)-1], u16[:len(dst)-1])
		dst[len(dst)-1] = 0
		return
	}
	copy(dst, u16)
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	t := activeTray
	if t != nil && t.wmTaskbarNew != 0 && msg == t.wmTaskbarNew {
		t.mu.Lock()
		nidCopy := t.nid
		t.mu.Unlock()
		procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nidCopy)))
		return 0
	}
	switch msg {
	case wmTrayCallback:
		ev := uint32(lParam & 0xFFFF)
		switch ev {
		case wmLButtonUp, wmLButtonDblClk:
			if t != nil {
				t.openOrActivateUI("")
			}
			return 0
		case wmRButtonUp, wmContextMenu:
			if t != nil {
				t.showContextMenu(hwnd)
			}
			return 0
		case ninBalloonUserClick:
			if t != nil {
				t.mu.Lock()
				page := t.notifyPage
				t.mu.Unlock()
				if page == "" {
					page = "goshare"
				}
				t.openOrActivateUI(page)
			}
			return 0
		}
	case wmTrayStop, wmClose:
		procPostQuitMessage.Call(0)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func (t *systemTray) showContextMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendItem := func(id uintptr, label string) {
		p, _ := windows.UTF16PtrFromString(label)
		procAppendMenuW.Call(hMenu, mfString, id, uintptr(unsafe.Pointer(p)))
	}
	appendItem(cmdOpenHub, "Open GoDeep")
	procSetMenuDefaultItem.Call(hMenu, cmdOpenHub, 0)
	appendItem(cmdOpenLauncher, "Command Launcher (Alt+Space)")
	appendItem(cmdOpenWinShell, "Win11 Shell Control Center")
	appendItem(cmdOpenClipHist, "Clipboard History & Emoji (Win+Shift+V)")
	appendItem(cmdOpenQuick, "Quick Settings & Volume (Win+Alt+Q)")
	appendItem(cmdTileWindows, "Tile Windows (Win+Alt+Y)")
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	if winshell.Default().Status(context.Background()).TryMode.Active {
		appendItem(cmdRestoreTaskbar, "Restore Windows Taskbar Now")
	} else {
		appendItem(cmdTryBar, "Try GoDeep Bar (15 min)")
	}
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendItem(cmdOpenShell, "Open Shell Terminal")
	appendItem(cmdOpenSQL, "Open SQL (SQLite)")
	appendItem(cmdOpenFiles, "Open Files (VFS)")
	appendItem(cmdOpenGoShare, "Open GoShare")
	appendItem(cmdOpenFocus, "Block or Allow a Site…")
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	autoFlags := uintptr(mfString)
	if isAutoStartEnabled() {
		autoFlags |= mfChecked
	}
	autoLabel, _ := windows.UTF16PtrFromString("Start at Windows Sign-In")
	procAppendMenuW.Call(hMenu, autoFlags, cmdToggleAutoRun, uintptr(unsafe.Pointer(autoLabel)))
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendItem(cmdQuit, "Quit GoDeep")

	var pt winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmReturnCmd|tpmNonotify,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		hwnd,
		0,
	)
	// Required by Win32 so the popup menu dismisses cleanly on next click.
	procPostMessageWTray.Call(hwnd, 0, 0, 0)

	switch cmd {
	case cmdOpenHub:
		t.openOrActivateUI("hub")
	case cmdOpenShell:
		t.openOrActivateUI("shell")
	case cmdOpenSQL:
		t.openOrActivateUI("sql")
	case cmdOpenFiles:
		t.openOrActivateUI("files")
	case cmdOpenGoShare:
		t.openOrActivateUI("goshare")
	case cmdOpenFocus:
		t.openOrActivateUI("focus")
	case cmdOpenWinShell:
		t.openOrActivateUI("winshell")
	case cmdOpenLauncher:
		if !t.hub.Notify(&hostipc.UIEvent{Event: "surface:toggle:launcher"}) {
			t.openOrActivateUI("winshell")
		}
	case cmdOpenClipHist:
		if !t.hub.Notify(&hostipc.UIEvent{Event: "surface:toggle:cliphist"}) {
			t.openOrActivateUI("winshell")
		}
	case cmdOpenQuick:
		if !t.hub.Notify(&hostipc.UIEvent{Event: "surface:toggle:quick"}) {
			t.openOrActivateUI("winshell")
		}
	case cmdTileWindows:
		_, _ = winshell.Default().TileCurrentMonitor("")
	case cmdTryBar:
		mgr := winshell.Default()
		_, _ = mgr.StartTryMode(context.Background(), 15, mgr.Config().BarEdge, true)
		if !t.hub.Notify(&hostipc.UIEvent{Event: "surface:open:bar"}) {
			t.openOrActivateUI("winshell")
		}
	case cmdRestoreTaskbar:
		winshell.Default().StopTryMode(context.Background())
		t.hub.Notify(&hostipc.UIEvent{Event: "surface:close:bar"})
	case cmdToggleAutoRun:
		_ = setAutoStart(!isAutoStartEnabled())
	case cmdQuit:
		if t.onQuit != nil {
			t.onQuit()
		}
		procPostQuitMessage.Call(0)
	}
}

func (t *systemTray) openOrActivateUI(page string) { openOrActivateUI(t.hub, page) }

// uiCommand starts GoDeepUI.exe from beside godeep.exe.
func uiCommand(page string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	uiExe := filepath.Join(filepath.Dir(exe), "GoDeepUI.exe")
	if _, err := os.Stat(uiExe); err != nil {
		return nil, err
	}
	cmd := exec.Command(uiExe, uiArgs(page)...)
	cmd.Dir = filepath.Dir(uiExe)
	return cmd, nil
}
