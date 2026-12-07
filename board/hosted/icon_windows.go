//go:build windows && !godeep

package hosted

import (
	"encoding/binary"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"godeep/assets/logo"
)

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
)

var (
	trayIconOnce sync.Once
	hTrayIcon    uintptr
)

// getTrayIcon loads a 32x32 Win32 HICON from the embedded godeep.ico resource.
func getTrayIcon() uintptr {
	trayIconOnce.Do(func() {
		hTrayIcon = loadICOFromBytes(logo.ICO, 32)
		if hTrayIcon == 0 {
			hTrayIcon = loadICOFromBytes(logo.ICO, 256)
		}
	})
	return hTrayIcon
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
