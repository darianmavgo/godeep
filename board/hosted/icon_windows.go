//go:build windows && !godeep

package hosted

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"image/png"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"godeep/assets/logo"
)

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procOpenClipboard            = user32.NewProc("OpenClipboard")
	procCloseClipboard           = user32.NewProc("CloseClipboard")
	procEmptyClipboard           = user32.NewProc("EmptyClipboard")
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procSetClipboardData         = user32.NewProc("SetClipboardData")
	procGetKeyState              = user32.NewProc("GetKeyState")

	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")

	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wmSetIcon              = 0x0080
	iconSmall              = 0
	iconBig                = 1
	cfUnicodeText          = 13
	dwmwaUseImmersiveDark  = 20
)

var (
	iconOnce   sync.Once
	hIconSmall uintptr
	hIconBig   uintptr
)

// setWindowIcon sets the Windows title bar, taskbar, and Alt+Tab icons for
// hwnd using the embedded multi-resolution godeep.ico.
func setWindowIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	iconOnce.Do(func() {
		hIconSmall = loadICOFromBytes(logo.ICO, 32)
		hIconBig = loadICOFromBytes(logo.ICO, 256)
		if hIconSmall == 0 {
			hIconSmall = hIconBig
		}
		if hIconBig == 0 {
			hIconBig = hIconSmall
		}
	})
	if hIconSmall != 0 {
		procPostMessageW.Call(hwnd, wmSetIcon, iconSmall, hIconSmall)
	}
	if hIconBig != 0 {
		procPostMessageW.Call(hwnd, wmSetIcon, iconBig, hIconBig)
	}
	// Enable native Windows 11 dark title bar to match godeep's dark desktop.
	dark := int32(1)
	procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDark, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
}

// readWindowsClipboard returns the current Windows clipboard text (UTF-8).
func readWindowsClipboard() string {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	return windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr)))
}

// writeWindowsClipboard puts text (UTF-8) onto the native Windows 11 clipboard.
func writeWindowsClipboard(text string) {
	u16, err := windows.UTF16FromString(text)
	if err != nil || len(u16) == 0 {
		return
	}
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	const gmemMoveable = 0x0002
	nbytes := uintptr(len(u16) * 2)
	h, _, _ := procGlobalAlloc.Call(gmemMoveable, nbytes)
	if h == 0 {
		return
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(h)
	procSetClipboardData.Call(cfUnicodeText, h)
}

// isCapsLockOn reports whether Windows Caps Lock (VK_CAPITAL = 0x14) is toggled on.
func isCapsLockOn() bool {
	const vkCapital = 0x14
	r, _, _ := procGetKeyState.Call(vkCapital)
	return r&1 != 0
}

// loadICOFromBytes picks the ICO entry closest to targetPx (width/height) and
// creates a Win32 HICON via CreateIconFromResourceEx.
func loadICOFromBytes(data []byte, targetPx int) uintptr {
	if len(data) < 6 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count == 0 || len(data) < 6+count*16 {
		return 0
	}
	bestIdx := -1
	bestDiff := 1 << 30
	for i := range count {
		off := 6 + i*16
		w := int(data[off])
		if w == 0 {
			w = 256
		}
		diff := w - targetPx
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return 0
	}
	off := 6 + bestIdx*16
	size := binary.LittleEndian.Uint32(data[off+8 : off+12])
	imgOff := binary.LittleEndian.Uint32(data[off+12 : off+16])
	if uint64(imgOff)+uint64(size) > uint64(len(data)) || size == 0 {
		return 0
	}
	raw := data[imgOff : imgOff+size]
	h, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&raw[0])),
		uintptr(len(raw)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer
		uintptr(targetPx),
		uintptr(targetPx),
		0,
	)
	return h
}

var splashLogo = sync.OnceValue(func() *image.RGBA {
	img, err := png.Decode(bytes.NewReader(logo.PNG192))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba
})
