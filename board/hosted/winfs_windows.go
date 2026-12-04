//go:build windows && !godeep

package hosted

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"godeep/fs/hostdir"
	"godeep/kernel/vfs"
)

// hostedExtraVolumes returns:
//   - "GODEEPDATA": persistent writable user data at %LOCALAPPDATA%\GoDeep\User Data
//     (mirroring Google Chrome's %LOCALAPPDATA%\Google\Chrome\User Data).
//   - "win": non-locking read-only view of the Windows C:\ filesystem.
func hostedExtraVolumes() map[string]vfs.Volume {
	vols := map[string]vfs.Volume{}

	if h, err := hostdir.OpenUserData(); err == nil {
		vols["GODEEPDATA"] = h
	}
	vols["win"] = &WinReadOnlyFS{base: `C:\`}
	return vols
}

// WinReadOnlyFS exposes a Windows drive (e.g. C:\) as a read-only godeep VFS
// volume without holding directory handles (so it never locks directories) and
// opening files with FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE (so
// reading a file never locks out other Windows applications).
type WinReadOnlyFS struct {
	base string
}

func (w *WinReadOnlyFS) resolve(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		return w.base, nil
	}
	rel := filepath.FromSlash(name)
	full := filepath.Join(w.base, rel)
	if !strings.HasPrefix(strings.ToLower(full), strings.ToLower(w.base)) {
		return "", &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return full, nil
}

func (w *WinReadOnlyFS) Open(name string) (fs.File, error) {
	full, err := w.resolve(name)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return os.Open(full)
	}
	p, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return nil, err
	}
	const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(p, windows.GENERIC_READ, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), full), nil
}

func (w *WinReadOnlyFS) ReadDir(name string) ([]fs.DirEntry, error) {
	full, err := w.resolve(name)
	if err != nil {
		return nil, err
	}
	return os.ReadDir(full)
}

func (w *WinReadOnlyFS) Stat(name string) (fs.FileInfo, error) {
	full, err := w.resolve(name)
	if err != nil {
		return nil, err
	}
	return os.Stat(full)
}

func (w *WinReadOnlyFS) Type() string  { return "winfs-ro" }
func (w *WinReadOnlyFS) Label() string { return strings.TrimSuffix(w.base, `\`) }
