package computer

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var globalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func memory() uint64 {
	// MEMORYSTATUSEX
	var s struct {
		length, load uint32
		total        uint64
		more         [6]uint64
	}
	s.length = uint32(unsafe.Sizeof(s))
	if ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return 0
	}
	return s.total
}

func systemVersion() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\WindowsRuntime\WellKnownContracts`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("Windows.Foundation.UniversalApiContract")
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.0", v>>16&0xffff, v&0xffff)
}

var getSysColor = windows.NewLazySystemDLL("user32.dll").NewProc("GetSysColor")

func systemColor(name string) (uint32, bool) {
	var at uintptr
	switch name {
	case "buttonface", "buttonhighlight", "buttonshadow", "threedface":
		at = 15 // COLOR_BTNFACE
	case "buttontext":
		at = 18 // COLOR_BTNTEXT
	case "graytext":
		at = 17 // COLOR_GRAYTEXT
	case "linktext", "visitedtext", "activetext":
		at = 26 // COLOR_HOTLIGHT
	case "canvas", "window", "field", "activecaption", "appworkspace", "background", "inactivecaption", "infobackground", "menu", "scrollbar":
		at = 5 // COLOR_WINDOW
	case "canvastext", "windowtext", "fieldtext", "captiontext", "infotext", "menutext":
		at = 8 // COLOR_WINDOWTEXT
	default:
		return 0, false
	}
	bgr, _, _ := getSysColor.Call(at)
	return uint32(bgr&0xff<<16 | bgr&0xff00 | bgr>>16&0xff), true
}
