//go:build !godeep

package main

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// mineFile holds how the Mac was after this program's last input. While it is
// still so, nobody else has used it.
var mineFile = filepath.Join("bin", "deploy", "macround-mine.txt")

// turn waits until this program may give input: at once (after quiet) if the
// Mac is as it left it, and after 15 unused minutes if somebody was there since.
// A window that somebody has used is theirs, however short a look it takes.
func (m *mac) turn(ctx context.Context, quiet time.Duration) error {
	now, err := m.use(ctx)
	if err != nil {
		return err
	}
	if was, err := os.ReadFile(mineFile); err != nil || string(was) != now {
		say("somebody may have used the Mac since the last input from here")
		quiet = max(quiet, 15*time.Minute)
	}
	return m.idle(ctx, quiet)
}

// mine notes how the Mac is after input from here.
func (m *mac) mine(ctx context.Context) error {
	time.Sleep(time.Second)
	s, err := m.use(ctx)
	if err != nil {
		return err
	}
	return os.WriteFile(mineFile, []byte(s), 0o600)
}
