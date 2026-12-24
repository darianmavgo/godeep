package webref

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// versionOf reads the version from the program's resources: on Windows
// chrome.exe --version opens a window instead of saying it.
func versionOf(path string) (string, error) {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		return "", err
	}
	info := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&info[0])); err != nil {
		return "", err
	}
	var v *windows.VS_FIXEDFILEINFO
	n := uint32(unsafe.Sizeof(*v))
	if err := windows.VerQueryValue(unsafe.Pointer(&info[0]), `\`, unsafe.Pointer(&v), &n); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%d.%d.%d", v.FileVersionMS>>16, v.FileVersionMS&0xffff, v.FileVersionLS>>16, v.FileVersionLS&0xffff), nil
}
