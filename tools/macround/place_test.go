//go:build !godeep

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQueue(t *testing.T) {
	file := filepath.Join(t.TempDir(), "queue.txt")
	is := func(first bool, want string) {
		t.Helper()
		got, err := inQueue(file)
		b, _ := os.ReadFile(file)
		if got != first || err != nil || string(b) != want {
			t.Errorf("first %v %v, queue %q; want %v, %q", got, err, b, first, want)
		}
	}
	is(true, "mac\n") // nobody waits
	os.WriteFile(file, []byte("youtube\r\ngaps"), 0o644)
	is(false, "youtube\r\ngaps\nmac\n")
	is(false, "youtube\r\ngaps\nmac\n") // once only
	os.WriteFile(file, []byte("mac\ngaps\n"), 0o644)
	is(true, "mac\ngaps\n")
	if err := leaveQueue(file); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "gaps\n" {
		t.Errorf("left: %q", b)
	}
}
