//go:build windows && !godeep

package winshell

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	ole32                    = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	procCoUninitialize       = ole32.NewProc("CoUninitialize")
	procCoCreateInstance     = ole32.NewProc("CoCreateInstance")
	procSetDeviceGammaRamp   = gdi32.NewProc("SetDeviceGammaRamp")
	procOpenClipboard        = user32.NewProc("OpenClipboard")
	procCloseClipboard       = user32.NewProc("CloseClipboard")
	procEmptyClipboard       = user32.NewProc("EmptyClipboard")
	procGetClipboardData     = user32.NewProc("GetClipboardData")
	procSetClipboardData     = user32.NewProc("SetClipboardData")
	procGlobalAlloc          = kernel32.NewProc("GlobalAlloc")
	procGlobalLock           = kernel32.NewProc("GlobalLock")
	procGlobalUnlock         = kernel32.NewProc("GlobalUnlock")
	procGlobalSize           = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory        = kernel32.NewProc("RtlMoveMemory")
)

const (
	spiSetWorkArea  = 0x002F
	hwndBroadcast   = 0xFFFF
	wmSettingChange = 0x001A
	cfUnicodeText   = 13
	gmemMoveable    = 0x0002

	coinitMultithreaded = 0x0
	clsctxAll           = 0x17
	eRender             = 0
	eConsole            = 0
)

var (
	workAreaMu    sync.Mutex
	origWorkAreas = make(map[string]Rect)
)

// findVerifiedExplorerTray locates Shell_TrayWnd and verifies its owner is
// `%SystemRoot%\explorer.exe` (prevents hiding third-party windows with the same class).
func findVerifiedExplorerTray() []uintptr {
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	wantExe := strings.ToLower(filepath.Join(sysRoot, "explorer.exe"))

	verify := func(hwnd uintptr) bool {
		if hwnd == 0 {
			return false
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == 0 {
			return false
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return false
		}
		defer windows.CloseHandle(h)
		var buf [windows.MAX_PATH]uint16
		n := uint32(len(buf))
		if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil || n == 0 {
			return false
		}
		return strings.ToLower(windows.UTF16ToString(buf[:n])) == wantExe
	}

	var out []uintptr
	clsMain, _ := windows.UTF16PtrFromString("Shell_TrayWnd")
	if h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(clsMain)), 0); verify(h) {
		out = append(out, h)
	}
	clsSec, _ := windows.UTF16PtrFromString("Shell_SecondaryTrayWnd")
	var prev uintptr
	for {
		h, _, _ := procFindWindowExW.Call(0, prev, uintptr(unsafe.Pointer(clsSec)), 0)
		if h == 0 {
			break
		}
		if verify(h) {
			out = append(out, h)
		}
		prev = h
	}
	return out
}

// HideStockTaskbar hides Explorer's verified taskbar windows and logs the
// change in the transactional Journal so RestoreStockTaskbar/Rollback can undo it.
func HideStockTaskbar(ctx context.Context, j *Journal) error {
	trays := findVerifiedExplorerTray()
	if len(trays) == 0 {
		return fmt.Errorf("winshell: verified explorer.exe Shell_TrayWnd not found")
	}
	if j != nil {
		_, _ = j.Record(ctx, JournalEntry{
			Component: "bar",
			Kind:      JournalTaskbar,
			Target:    "Shell_TrayWnd",
			Existed:   true,
			OldString: "visible",
			NewString: "hidden",
			Note:      "Hidden while GoDeep bar overlay is active",
		})
	}
	for _, h := range trays {
		procShowWindow.Call(h, swHide)
	}
	return nil
}

// RestoreStockTaskbar restores Explorer's verified taskbar windows immediately.
func RestoreStockTaskbar() error {
	for _, h := range findVerifiedExplorerTray() {
		procShowWindow.Call(h, swShow)
	}
	return nil
}

// ReserveMonitorWorkArea shrinks the monitor work area to make room for GoDeep's
// edge-docked bar, broadcasting WM_SETTINGCHANGE non-blockingly and skipping
// updates while a fullscreen game/video is active (QUNS brake).
func ReserveMonitorWorkArea(ctx context.Context, j *Journal, mon Monitor, edge BarEdge, heightPx int) error {
	if fs := QueryFullscreenState(); fs.Suppress {
		return nil // freeze SPI_SETWORKAREA while fullscreen is active
	}
	next := ReserveBarWorkArea(mon.Bounds, edge, heightPx)
	workAreaMu.Lock()
	if _, saved := origWorkAreas[mon.ID]; !saved {
		origWorkAreas[mon.ID] = mon.WorkArea
	}
	workAreaMu.Unlock()

	if j != nil {
		_, _ = j.Record(ctx, JournalEntry{
			Component: "bar",
			Kind:      JournalWorkArea,
			Target:    mon.ID,
			Existed:   true,
			OldString: fmt.Sprintf("%d,%d,%d,%d", mon.WorkArea.Left, mon.WorkArea.Top, mon.WorkArea.Right, mon.WorkArea.Bottom),
			NewString: fmt.Sprintf("%d,%d,%d,%d", next.Left, next.Top, next.Right, next.Bottom),
		})
	}

	rc := winRect{Left: int32(next.Left), Top: int32(next.Top), Right: int32(next.Right), Bottom: int32(next.Bottom)}
	r, _, err := procSystemParametersInfoW.Call(spiSetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0)
	if r == 0 {
		return fmt.Errorf("SPI_SETWORKAREA: %w", err)
	}
	// Non-blocking broadcast instead of SPIF_SENDCHANGE (never stalls on hung windows).
	procPostMessageW.Call(hwndBroadcast, wmSettingChange, spiSetWorkArea, 0)
	return nil
}

// RestoreWorkAreas puts every modified monitor work area back to its saved rect.
func RestoreWorkAreas() error {
	workAreaMu.Lock()
	saved := origWorkAreas
	origWorkAreas = make(map[string]Rect)
	workAreaMu.Unlock()

	for _, orig := range saved {
		rc := winRect{Left: int32(orig.Left), Top: int32(orig.Top), Right: int32(orig.Right), Bottom: int32(orig.Bottom)}
		procSystemParametersInfoW.Call(spiSetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0)
	}
	if len(saved) > 0 {
		procPostMessageW.Call(hwndBroadcast, wmSettingChange, spiSetWorkArea, 0)
	}
	return nil
}

// SetIFEORedirect installs or removes a reversible Image File Execution Options
// Debugger redirect (e.g. taskmgr.exe -> GoDeepUI.exe --page winshell) after
// snapshotting any pre-existing Debugger value into the Journal.
func SetIFEORedirect(ctx context.Context, j *Journal, targetExe, debuggerCmd string, enable bool) error {
	targetExe = filepath.Base(strings.TrimSpace(targetExe))
	if targetExe == "" || !strings.HasSuffix(strings.ToLower(targetExe), ".exe") {
		return fmt.Errorf("winshell: invalid IFEO target %q", targetExe)
	}
	regPath := `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\` + targetExe

	var existed bool
	var oldVal string
	if rk, err := registry.OpenKey(registry.LOCAL_MACHINE, regPath, registry.QUERY_VALUE); err == nil {
		if v, _, err := rk.GetStringValue("Debugger"); err == nil {
			existed = true
			oldVal = v
		}
		rk.Close()
	}

	if !enable {
		if j != nil {
			_, _, err := RollbackJournal(ctx, j, "ifeo:"+strings.ToLower(targetExe))
			return err
		}
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, regPath, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		err = k.DeleteValue("Debugger")
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}

	if j != nil {
		if _, err := j.Record(ctx, JournalEntry{
			Component: "ifeo:" + strings.ToLower(targetExe),
			Kind:      JournalIFEO,
			Target:    `HKLM\` + regPath,
			Name:      "Debugger",
			Existed:   existed,
			OldString: oldVal,
			NewString: debuggerCmd,
			Note:      "IFEO redirect for " + targetExe,
		}); err != nil {
			return err
		}
	}

	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, regPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open IFEO key (requires administrator): %w", err)
	}
	defer k.Close()
	return k.SetStringValue("Debugger", debuggerCmd)
}

// RollbackJournal replays journal entries in reverse chronological order,
// degrading UCPD.sys ACCESS_DENIED errors to soft warnings.
func RollbackJournal(ctx context.Context, j *Journal, component string) (int, []string, error) {
	if j == nil {
		return 0, nil, nil
	}
	entries, err := j.List(ctx)
	if err != nil {
		return 0, nil, err
	}
	ordered := RollbackOrder(entries, component)
	undone := 0
	var warnings []string

	for _, e := range ordered {
		var opErr error
		switch e.Kind {
		case JournalTaskbar:
			opErr = RestoreStockTaskbar()
		case JournalWorkArea:
			opErr = RestoreWorkAreas()
		case JournalIFEO, JournalRegString, JournalRegDword:
			opErr = restoreRegistryEntry(e)
		}
		if opErr != nil {
			if errors.Is(opErr, windows.ERROR_ACCESS_DENIED) && IsUCPDProtected(e.Target, e.Name) {
				warnings = append(warnings, fmt.Sprintf("UCPD-protected %s\\%s skipped", e.Target, e.Name))
				_ = j.Delete(ctx, e.Seq)
				continue
			}
			warnings = append(warnings, fmt.Sprintf("seq %d (%s): %v", e.Seq, e.Target, opErr))
			continue
		}
		_ = j.Delete(ctx, e.Seq)
		undone++
	}
	return undone, warnings, nil
}

func restoreRegistryEntry(e JournalEntry) error {
	root, sub, ok := splitRegRoot(e.Target)
	if !ok {
		return fmt.Errorf("unknown registry root in %q", e.Target)
	}
	k, err := registry.OpenKey(root, sub, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) && !e.Existed {
			return nil
		}
		return err
	}
	defer k.Close()
	if !e.Existed {
		err := k.DeleteValue(e.Name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	if e.Kind == JournalRegDword {
		return k.SetDWordValue(e.Name, e.OldDword)
	}
	return k.SetStringValue(e.Name, e.OldString)
}

func splitRegRoot(full string) (registry.Key, string, bool) {
	if strings.HasPrefix(full, `HKLM\`) {
		return registry.LOCAL_MACHINE, full[5:], true
	}
	if strings.HasPrefix(full, `HKCU\`) {
		return registry.CURRENT_USER, full[5:], true
	}
	return 0, "", false
}

// --- Direct COM Core Audio (IMMDeviceEnumerator + IAudioEndpointVolume) ---

var (
	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioEndpointVolume = windows.GUID{Data1: 0x5CDF2C82, Data2: 0x841E, Data3: 0x4546, Data4: [8]byte{0x97, 0x22, 0x0C, 0xF7, 0x40, 0x78, 0x22, 0x9A}}
)

type comObject struct {
	vtbl *[24]uintptr
}

func withEndpointVolume(fn func(epv *comObject) error) error {
	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	shouldUninit := hr == 0 || hr == 1 // S_OK or S_FALSE
	if shouldUninit {
		defer procCoUninitialize.Call()
	}

	var enumPtr *comObject
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumPtr)),
	)
	if hr != 0 || enumPtr == nil {
		return fmt.Errorf("CoCreateInstance(MMDeviceEnumerator): 0x%x", uint32(hr))
	}
	defer comRelease(enumPtr)

	// IMMDeviceEnumerator::GetDefaultAudioEndpoint is vtable slot 4.
	var devPtr *comObject
	hr, _, _ = syscall.SyscallN(enumPtr.vtbl[4], uintptr(unsafe.Pointer(enumPtr)), eRender, eConsole, uintptr(unsafe.Pointer(&devPtr)))
	if hr != 0 || devPtr == nil {
		return fmt.Errorf("GetDefaultAudioEndpoint: 0x%x", uint32(hr))
	}
	defer comRelease(devPtr)

	// IMMDevice::Activate is vtable slot 3.
	var epvPtr *comObject
	hr, _, _ = syscall.SyscallN(devPtr.vtbl[3], uintptr(unsafe.Pointer(devPtr)), uintptr(unsafe.Pointer(&iidIAudioEndpointVolume)), clsctxAll, 0, uintptr(unsafe.Pointer(&epvPtr)))
	if hr != 0 || epvPtr == nil {
		return fmt.Errorf("IMMDevice::Activate(IAudioEndpointVolume): 0x%x", uint32(hr))
	}
	defer comRelease(epvPtr)

	return fn(epvPtr)
}

func comRelease(obj *comObject) {
	if obj == nil || obj.vtbl == nil {
		return
	}
	syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
}

// GetAudioState reads the default Windows playback device's volume and mute via COM Core Audio.
func GetAudioState() AudioState {
	st := AudioState{DeviceName: "Default Output"}
	err := withEndpointVolume(func(epv *comObject) error {
		// IAudioEndpointVolume::GetMasterVolumeLevelScalar = slot 9, GetMute = slot 15.
		var scalar float32
		if hr, _, _ := syscall.SyscallN(epv.vtbl[9], uintptr(unsafe.Pointer(epv)), uintptr(unsafe.Pointer(&scalar))); hr != 0 {
			return fmt.Errorf("GetMasterVolumeLevelScalar: 0x%x", uint32(hr))
		}
		var muted int32
		_, _, _ = syscall.SyscallN(epv.vtbl[15], uintptr(unsafe.Pointer(epv)), uintptr(unsafe.Pointer(&muted)))
		st.Available = true
		st.VolumePct = int(math.Round(float64(scalar) * 100.0))
		st.Muted = muted != 0
		return nil
	})
	if err != nil {
		st.Note = err.Error()
	}
	return st
}

// SetMasterVolume sets Windows master output volume (0..100) via Core Audio.
func SetMasterVolume(pct int) error {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return withEndpointVolume(func(epv *comObject) error {
		// IAudioEndpointVolume::SetMasterVolumeLevelScalar = slot 7.
		bits := math.Float32bits(float32(pct) / 100.0)
		hr, _, _ := syscall.SyscallN(epv.vtbl[7], uintptr(unsafe.Pointer(epv)), uintptr(bits), 0)
		if hr != 0 {
			return fmt.Errorf("SetMasterVolumeLevelScalar: 0x%x", uint32(hr))
		}
		return nil
	})
}

// ToggleMute toggles master output mute via Core Audio and returns the new state.
func ToggleMute() (bool, error) {
	var next bool
	err := withEndpointVolume(func(epv *comObject) error {
		var cur int32
		_, _, _ = syscall.SyscallN(epv.vtbl[15], uintptr(unsafe.Pointer(epv)), uintptr(unsafe.Pointer(&cur)))
		want := int32(1)
		if cur != 0 {
			want = 0
		}
		hr, _, _ := syscall.SyscallN(epv.vtbl[14], uintptr(unsafe.Pointer(epv)), uintptr(want), 0)
		if hr != 0 {
			return fmt.Errorf("SetMute: 0x%x", uint32(hr))
		}
		next = want != 0
		return nil
	})
	return next, err
}

// SetNightLight applies a smooth GDI gamma-ramp blue-light filter (warmth 0..100)
// without depending on Windows' undocumented CloudStore blob.
func SetNightLight(enable bool, warmth int) error {
	if warmth < 0 {
		warmth = 0
	}
	if warmth > 100 {
		warmth = 100
	}
	var ramp [3][256]uint16
	rGain, gGain, bGain := 1.0, 1.0, 1.0
	if enable {
		t := float64(warmth) / 100.0
		gGain = 1.0 - 0.18*t
		bGain = 1.0 - 0.45*t
	}
	for i := 0; i < 256; i++ {
		base := float64(i * 256)
		ramp[0][i] = uint16(math.Min(65535, base*rGain))
		ramp[1][i] = uint16(math.Min(65535, base*gGain))
		ramp[2][i] = uint16(math.Min(65535, base*bGain))
	}
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return fmt.Errorf("GetDC(NULL) failed")
	}
	defer procReleaseDC.Call(0, hdc)
	r, _, err := procSetDeviceGammaRamp.Call(hdc, uintptr(unsafe.Pointer(&ramp[0][0])))
	if r == 0 {
		return fmt.Errorf("SetDeviceGammaRamp: %w", err)
	}
	return nil
}

// ReadClipboardText reads CF_UNICODETEXT directly from the Windows clipboard.
func ReadClipboardText() (string, error) {
	if r, _, err := procOpenClipboard.Call(0); r == 0 {
		return "", err
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil
	}
	sz, _, _ := procGlobalSize.Call(h)
	if sz < 2 || sz > 4<<20 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", nil
	}
	defer procGlobalUnlock.Call(h)
	buf := make([]uint16, sz/2)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, uintptr(len(buf)*2))
	return windows.UTF16ToString(buf), nil
}

// WriteClipboardText writes s as CF_UNICODETEXT directly to the Windows clipboard.
func WriteClipboardText(s string) error {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	if r, _, err := procOpenClipboard.Call(0); r == 0 {
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()

	nbytes := uintptr(len(u16) * 2)
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, nbytes)
	if hMem == 0 {
		return err
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock failed")
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&u16[0])), nbytes)
	procGlobalUnlock.Call(hMem)
	if r, _, err := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
		return err
	}
	return nil
}
