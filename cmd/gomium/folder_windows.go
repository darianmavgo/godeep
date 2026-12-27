package gomium

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	coTaskMemFree    = ole32.NewProc("CoTaskMemFree")

	clsidFileOpenDialog = syscall.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = syscall.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
)

// comObject is an object of COM: its first word leads to its methods.
type comObject struct{ methods *[32]uintptr }

// The places of the methods that are used (shobjidl_core.h).
const (
	comRelease = 2
	// IFileOpenDialog
	dialogShow       = 3
	dialogSetOptions = 9
	dialogGetOptions = 10
	dialogGetResult  = 20
	// IShellItem
	itemGetDisplayName = 5
)

func (o *comObject) call(method int, a ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, a...)...)
	return r
}

// folderPath has the person choose a folder in the dialog that Chromium uses for that.
func folderPath(_ context.Context, owner uintptr) (string, error) {
	runtime.LockOSThread() // the dialog has its messages here
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitializeEx.Call(0, 2 /* COINIT_APARTMENTTHREADED */); int32(r) >= 0 {
		defer coUninitialize.Call()
	}
	failed := func(what string, r uintptr) (string, error) {
		return "", fmt.Errorf("the dialog to choose a folder failed: %s: %#x", what, uint32(r))
	}
	var dialog, item *comObject
	if r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, 1 /* CLSCTX_INPROC_SERVER */, uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog))); int32(r) < 0 {
		return failed("CoCreateInstance", r)
	}
	defer dialog.call(comRelease)
	var options uint32
	if r := dialog.call(dialogGetOptions, uintptr(unsafe.Pointer(&options))); int32(r) < 0 {
		return failed("GetOptions", r)
	}
	const noChangeDir, pickFolders, forceFileSystem, pathMustExist = 0x8, 0x20, 0x40, 0x800
	if r := dialog.call(dialogSetOptions, uintptr(options|noChangeDir|pickFolders|forceFileSystem|pathMustExist)); int32(r) < 0 {
		return failed("SetOptions", r)
	}
	if r := dialog.call(dialogShow, owner); uint32(r) == 0x800704c7 /* ERROR_CANCELLED */ {
		return "", nil // they changed their mind
	} else if int32(r) < 0 {
		return failed("Show", r)
	}
	if r := dialog.call(dialogGetResult, uintptr(unsafe.Pointer(&item))); int32(r) < 0 {
		return failed("GetResult", r)
	}
	defer item.call(comRelease)
	var name *uint16
	if r := item.call(itemGetDisplayName, 0x80058000 /* SIGDN_FILESYSPATH */, uintptr(unsafe.Pointer(&name))); int32(r) < 0 {
		return failed("GetDisplayName", r)
	}
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(name)))
	return syscall.UTF16ToString(unsafe.Slice(name, length(name))), nil
}

// length is that of the text at p, which ends with a zero.
func length(p *uint16) (n int) {
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return n
}
