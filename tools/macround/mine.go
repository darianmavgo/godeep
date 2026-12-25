//go:build !godeep

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// mineFile holds how the Mac was after this program's last input. While it is
// still so, nobody else has used it.
var mineFile = filepath.Join("bin", "deploy", "macround-mine.txt")

// turn says whether this program may give input now. It doesn't wait (the owner:
// "dont do input timers just keep moving"), but once somebody else has used the
// Mac, its windows are theirs: no input until -theirs, after a look at it.
func (m *mac) turn(ctx context.Context, theirs bool) error {
	if theirs {
		return nil
	}
	now, err := m.use(ctx)
	if err != nil {
		return err
	}
	if was, err := os.ReadFile(mineFile); err != nil || string(was) != now {
		return errors.New("somebody may have used the Mac since the last input from here: look first; -theirs gives input all the same")
	}
	return nil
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
