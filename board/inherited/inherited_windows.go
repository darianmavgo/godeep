package inherited

import (
	"encoding/binary"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startup is STARTUPINFOW, with the two fields that Windows calls reserved: C programs hand
// their open files on in them, as their number, a byte of flags for each and a handle for each
// (the CRT's ioinit.cpp). Node.js, which starts browsers for Puppeteer, does so too.
type startup struct { // x/sys hides the two
	windows.StartupInfo
}

const (
	reserved = unsafe.Offsetof(windows.StartupInfo{}.ShowWindow) + 2 // cbReserved2
	open     = 1                                                     // FOPEN
	most     = 1 << 16
)

// File is the file with a number.
func File(n int) (*os.File, error) {
	var s startup
	if err := windows.GetStartupInfo(&s.StartupInfo); err != nil {
		return nil, err
	}
	at := unsafe.Pointer(&s.StartupInfo)
	size := *(*uint16)(unsafe.Add(at, reserved))
	// lpReserved2 is the pointer after it.
	data := *(**byte)(unsafe.Add(at, unsafe.Offsetof(s.StdInput)-unsafe.Sizeof(uintptr(0))))
	if data == nil || size < 4 {
		return nil, os.ErrNotExist
	}
	h, ok := handleIn(unsafe.Slice(data, size), n)
	if !ok {
		return nil, os.ErrNotExist
	}
	return Handle(h)
}

// handleIn finds the file n in what a C program hands on.
func handleIn(b []byte, n int) (uint64, bool) {
	const wide = int(unsafe.Sizeof(uintptr(0)))
	if len(b) < 4 {
		return 0, false
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if count > most || len(b) < int(count)*(1+wide) || n < 0 || n >= int(count) || b[n]&open == 0 {
		return 0, false
	}
	at := b[int(count)+n*wide:]
	h := uint64(binary.LittleEndian.Uint32(at))
	if wide == 8 {
		h = binary.LittleEndian.Uint64(at)
	}
	return h, h != 0 && int64(h) != -1 && int64(h) != -2
}

// Handle is the file with a handle of this program (--remote-debugging-io-pipes).
func Handle(h uint64) (*os.File, error) {
	kind, err := windows.GetFileType(windows.Handle(h))
	if err != nil || kind != windows.FILE_TYPE_PIPE {
		return nil, fmt.Errorf("handle %d: no pipe", h)
	}
	return os.NewFile(uintptr(h), "pipe"), nil
}
