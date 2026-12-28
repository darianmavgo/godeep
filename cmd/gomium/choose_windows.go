package gomium

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/darianmavgo/gomium/web/content"
)

var (
	comdlg32        = syscall.NewLazyDLL("comdlg32.dll")
	getOpenFileName = comdlg32.NewProc("GetOpenFileNameW")
	getSaveFileName = comdlg32.NewProc("GetSaveFileNameW")
	commDlgError    = comdlg32.NewProc("CommDlgExtendedError")
	ole32           = syscall.NewLazyDLL("ole32.dll")
	coInitializeEx  = ole32.NewProc("CoInitializeEx")
	coUninitialize  = ole32.NewProc("CoUninitialize")
)

// openFileName is OPENFILENAMEW.
type openFileName struct {
	size            uint32
	owner, instance uintptr
	filter          *uint16
	customFilter    *uint16
	maxCustomFilter uint32
	filterIndex     uint32
	file            *uint16
	maxFile         uint32
	fileTitle       *uint16
	maxFileTitle    uint32
	initialDir      *uint16
	title           *uint16
	flags           uint32
	fileOffset      uint16
	fileExtension   uint16
	defExt          *uint16
	custData        uintptr
	hook            uintptr
	templateName    *uint16
	reserved        uintptr
	reserved2       uint32
	flagsEx         uint32
}

const (
	ofnOverwritePrompt  = 0x2
	ofnNoChangeDir      = 0x8
	ofnHideReadOnly     = 0x4
	ofnAllowMultiSelect = 0x200
	ofnPathMustExist    = 0x800
	ofnFileMustExist    = 0x1000
	ofnExplorer         = 0x80000
)

// savePath asks where a file goes, beginning with path.
func savePath(_ context.Context, owner uintptr, path string) (string, error) {
	runtime.LockOSThread() // the dialog has its messages here
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitializeEx.Call(0, 2 /* COINIT_APARTMENTTHREADED */); int32(r) >= 0 {
		defer coUninitialize.Call()
	}
	var ask content.FileAsk
	if ext := strings.TrimPrefix(filepath.Ext(path), "."); ext != "" {
		ask.About, ask.Ends = strings.ToUpper(ext)+" File", []string{ext}
	}
	filter := chooserFilter(ask)
	dir, err := syscall.UTF16FromString(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 1<<15)
	copy(buf[:len(buf)-1], utf16.Encode([]rune(filepath.Base(path))))
	var ext *uint16 // the name gets it if the person writes none
	if len(ask.Ends) > 0 {
		if ext, err = syscall.UTF16PtrFromString(ask.Ends[0]); err != nil {
			return "", err
		}
	}
	o := openFileName{
		owner: owner, filter: &filter[0], filterIndex: 1, file: &buf[0], maxFile: uint32(len(buf)), initialDir: &dir[0], defExt: ext,
		flags: ofnNoChangeDir | ofnHideReadOnly | ofnPathMustExist | ofnOverwritePrompt | ofnExplorer,
	}
	o.size = uint32(unsafe.Sizeof(o))
	if ok, _, _ := getSaveFileName.Call(uintptr(unsafe.Pointer(&o))); ok == 0 {
		if code, _, _ := commDlgError.Call(); code != 0 {
			return "", fmt.Errorf("the dialog to save a file failed: %#x", code)
		}
		return "", nil // they changed their mind
	}
	return syscall.UTF16ToString(buf), nil
}

func choosePaths(_ context.Context, owner uintptr, ask content.FileAsk) ([]string, error) {
	runtime.LockOSThread() // the dialog has its messages here
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitializeEx.Call(0, 2 /* COINIT_APARTMENTTHREADED */); int32(r) >= 0 {
		defer coUninitialize.Call()
	}
	filter := chooserFilter(ask)
	buf := make([]uint16, 1<<16)
	o := openFileName{
		owner: owner, filter: &filter[0], filterIndex: 1, file: &buf[0], maxFile: uint32(len(buf)),
		flags: ofnNoChangeDir | ofnHideReadOnly | ofnPathMustExist | ofnFileMustExist | ofnExplorer,
	}
	o.size = uint32(unsafe.Sizeof(o))
	if ask.Several {
		o.flags |= ofnAllowMultiSelect
	}
	if ok, _, _ := getOpenFileName.Call(uintptr(unsafe.Pointer(&o))); ok == 0 {
		if code, _, _ := commDlgError.Call(); code != 0 {
			return nil, fmt.Errorf("the dialog to choose files failed: %#x", code)
		}
		return nil, nil // they changed their mind
	}
	return chosenPaths(buf), nil
}

// chooserFilter is what the dialog can show: pairs of a text and patterns.
func chooserFilter(ask content.FileAsk) []uint16 {
	var l []string
	if len(ask.Ends) > 0 {
		patterns := "*." + strings.Join(ask.Ends, ";*.")
		l = append(l, ask.About+" ("+patterns+")", patterns)
	}
	l = append(l, "All Files (*.*)", "*.*")
	return utf16.Encode([]rune(strings.Join(l, "\x00") + "\x00\x00"))
}

// chosenPaths reads the answer: one path, or a folder and the names in it.
func chosenPaths(buf []uint16) []string {
	var l []string
	for len(buf) > 0 && buf[0] != 0 {
		n := 0
		for n < len(buf) && buf[n] != 0 {
			n++
		}
		l = append(l, string(utf16.Decode(buf[:n])))
		buf = buf[min(n+1, len(buf)):]
	}
	if len(l) < 2 {
		return l
	}
	for i, name := range l[1:] {
		l[i+1] = filepath.Join(l[0], name)
	}
	return l[1:]
}
