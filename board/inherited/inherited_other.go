//go:build !windows

package inherited

import (
	"fmt"
	"os"
)

// File is the file with a number.
func File(n int) (*os.File, error) {
	f := os.NewFile(uintptr(n), fmt.Sprint("file ", n))
	if f == nil {
		return nil, os.ErrInvalid
	}
	if _, err := f.Stat(); err != nil {
		return nil, err
	}
	return f, nil
}

// Handle is for Windows.
func Handle(uint64) (*os.File, error) { return nil, os.ErrInvalid }
