package gomium

import (
	"encoding/binary"
	"sync"
	"unsafe"

	"gioui.org/app"
	"gioui.org/io/event"
	"golang.org/x/sys/windows"

	"godeep/assets/logo"
)

var (
	user32Icon                   = windows.NewLazySystemDLL("user32.dll")
	procCreateIconFromResourceEx = user32Icon.NewProc("CreateIconFromResourceEx")
	procSendMessageWIcon         = user32Icon.NewProc("SendMessageW")

	gomiumIconsOnce sync.Once
	gomiumIconBig   uintptr
	gomiumIconSmall uintptr
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

// handleOf is the system's handle of the window, if e tells it.
func handleOf(e event.Event) (h uintptr, ok bool) {
	v, ok := e.(app.Win32ViewEvent)
	return v.HWND, ok
}

// setWindowIcon assigns Gomium's own embedded icon (assets/logo/gomium.ico) to
// the native Win32 window title bar and taskbar button.
func setWindowIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	gomiumIconsOnce.Do(func() {
		gomiumIconBig = createICOFrame(logo.GomiumICO, 64)
		if gomiumIconBig == 0 {
			gomiumIconBig = createICOFrame(logo.GomiumICO, 256)
		}
		gomiumIconSmall = createICOFrame(logo.GomiumICO, 32)
		if gomiumIconSmall == 0 {
			gomiumIconSmall = gomiumIconBig
		}
	})
	if gomiumIconBig != 0 {
		procSendMessageWIcon.Call(hwnd, wmSetIcon, iconBig, gomiumIconBig)
	}
	if gomiumIconSmall != 0 {
		procSendMessageWIcon.Call(hwnd, wmSetIcon, iconSmall, gomiumIconSmall)
	}
}

func createICOFrame(ico []byte, wantSize int) uintptr {
	if len(ico) < 6 {
		return 0
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	bestOff, bestLen, bestDiff := 0, 0, 1<<30
	for i := 0; i < count; i++ {
		e := 6 + i*16
		if e+16 > len(ico) {
			break
		}
		sz := int(ico[e])
		if sz == 0 {
			sz = 256
		}
		sizeBytes := int(binary.LittleEndian.Uint32(ico[e+8 : e+12]))
		offset := int(binary.LittleEndian.Uint32(ico[e+12 : e+16]))
		if offset < 0 || sizeBytes <= 0 || offset+sizeBytes > len(ico) {
			continue
		}
		diff := sz - wantSize
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			bestOff = offset
			bestLen = sizeBytes
		}
	}
	if bestLen == 0 {
		return 0
	}
	frame := ico[bestOff : bestOff+bestLen]
	h, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&frame[0])),
		uintptr(len(frame)),
		1,          // TRUE = icon
		0x00030000, // Windows icon format version
		uintptr(wantSize),
		uintptr(wantSize),
		0,
	)
	return h
}
