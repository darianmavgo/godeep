// Copyright (c) 2017, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

// godeep: this file was stdin_js.go (//go:build js); it now builds
// everywhere and stdin_os.go is gone. See README.godeep.md.

package interp

import (
	"io"
	"time"
)

// godeep's shell runs no OS subprocesses (commands are builtins and
// Procs in the same address space), so pipes are in-process [io.Pipe]s
// and any reader can be used as stdin directly. Read deadlines are not
// supported: SetReadDeadline is a no-op, so a blocked `read` builtin
// unblocks on the next write rather than on context cancellation.

// stdinFile is the runner's standard input: any reader satisfying this
// interface works.
type stdinFile interface {
	io.ReadCloser
	SetReadDeadline(t time.Time) error
}

// readerFile adapts a plain reader into a stdinFile.
type readerFile struct {
	io.Reader
}

func (r readerFile) Close() error {
	if c, ok := r.Reader.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (readerFile) SetReadDeadline(t time.Time) error { return nil }

// newPipe returns an in-process pipe.
func newPipe() (stdinFile, *io.PipeWriter, error) {
	pr, pw := io.Pipe()
	return readerFile{pr}, pw, nil
}

// newStdinFile converts a reader into the runner's stdin. Without
// subprocesses there is no need to copy through a pipe.
func newStdinFile(r io.Reader) (stdinFile, error) {
	if r == nil {
		return nil, nil
	}
	return readerFile{r}, nil
}

// stdinTerminal always reports false: stdin is never an OS terminal.
func stdinTerminal(stdin stdinFile) (int, bool) { return -1, false }
