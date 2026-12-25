//go:build !godeep

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// mineFile holds how the Mac was after this program's last input. While it is
// still so, nobody else has used it.
var mineFile = filepath.Join("bin", "deploy", "macround-mine.txt")

// turn says whether this program may give input now. It doesn't wait (the owner:
// "dont do input timers just keep moving"), but what somebody else opened or
// used since the last input from here is theirs: closing it is refused.
func (m *mac) turn(ctx context.Context, steps []string) error {
	now, err := m.use(ctx)
	if err != nil {
		return err
	}
	was, err := os.ReadFile(mineFile)
	if err == nil && string(was) == now {
		return nil
	}
	say("somebody may have used the Mac since the last input from here")
	for _, s := range steps {
		if closes(s) {
			return fmt.Errorf("%s would close what may be theirs; look first, then -theirs", s)
		}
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
