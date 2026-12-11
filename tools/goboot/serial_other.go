//go:build !darwin && !linux

package goboot

import (
	"errors"
	"io"
)

func openSerial(string) (io.ReadWriteCloser, error) {
	return nil, errors.New("goboot proxy: serial devices are supported on macOS and Linux; use -tcp")
}
