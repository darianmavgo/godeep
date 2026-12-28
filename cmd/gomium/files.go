package gomium

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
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

// writeFile writes a new file, or more at the end of one.
func writeFile(_ context.Context, path string, data []byte, more bool) error {
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if more {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// partFile is a download that is still coming, with another name until it is whole.
type partFile struct {
	*os.File
	dir, name string // where it is to be
	over      bool   // instead of a file with that name
}

func beginIn(dir, name string) (*partFile, error) {
	for {
		f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("Unconfirmed %d.crdownload", rand.IntN(1e6))), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &partFile{File: f, dir: dir, name: name}, nil
	}
}

func (f *partFile) Keep() (string, error) {
	err := f.Close()
	if err == nil && f.over {
		to := filepath.Join(f.dir, f.name)
		if err = os.Rename(f.Name(), to); err == nil {
			return to, nil
		}
	} else if err == nil {
		var to string
		if to, err = saveIn(f.dir, f.name, nil, 0o644); err == nil { // the name is taken now
			if err = os.Rename(f.Name(), to); err == nil {
				return to, nil
			}
			_ = os.Remove(to)
		}
	}
	_ = os.Remove(f.Name())
	return "", err
}

func (f *partFile) Drop() {
	_ = f.Close()
	_ = os.Remove(f.Name())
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
