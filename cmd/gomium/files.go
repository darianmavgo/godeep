package gomium

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// saveIn saves a download in dir, never over another file: a name that is taken
// gets a number, as in Chromium.
func saveIn(dir, name string, data []byte, mode fs.FileMode) (string, error) {
	name = filepath.Base(name)
	ext := extension(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	for i := range 101 { // kMaxUniqueFiles
		if i > 0 {
			name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		to := filepath.Join(dir, name)
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = out.Write(data)
		if err = errors.Join(err, out.Close()); err != nil {
			_ = os.Remove(to) // a part of it
		}
		return to, err
	}
	return "", fs.ErrExist
}

// extension is FilePath::Extension: that of a packed file has two parts, such as
// .tar.gz.
func extension(name string) string {
	last := filepath.Ext(name)
	before := filepath.Ext(strings.TrimSuffix(name, last))
	switch strings.ToLower(last) {
	case ".bz", ".bz2", ".gz", ".lz", ".lzma", ".lzo", ".xz", ".z", ".zst":
		if n := len(before) - 1; n >= 1 && n <= 4 {
			return before + last
		}
	case ".js":
		if strings.EqualFold(before, ".user") {
			return before + last
		}
	}
	return last
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// showFile shows a file in its folder.
func showFile(path string) error {
	if !isFile(path) {
		return fs.ErrNotExist
	}
	cmd := exec.Command("xdg-open", filepath.Dir(path))
	switch runtime.GOOS {
	case "windows":
		cmd = explorer(path)
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
