//go:build !godeep

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The threads that work on this PC share places for heavy jobs: a folder is
// taken by making it, and owner.txt in it says by whom.
const places = 2

func placesDir() string { return filepath.Join(os.TempDir(), "godeep-heavy") }

// place waits for a place and returns what gives it back. Another thread's is
// never touched, however old it is.
func place(ctx context.Context, wait time.Duration) (leave func(), err error) {
	dir := placesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	owner := fmt.Sprintf("Deploy and confirm Godeep on Mac, macround %d, %s\n", os.Getpid(), time.Now().Format(time.ANSIC))
	told := false
	for by := time.Now().Add(wait); ; {
		var others []string
		for i := 1; i <= places; i++ {
			p := filepath.Join(dir, fmt.Sprint(i))
			file := filepath.Join(p, "owner.txt")
			if os.Mkdir(p, 0o755) == nil {
				if err := os.WriteFile(file, []byte(owner), 0o644); err != nil {
					return nil, err
				}
				say("place %d", i)
				return func() {
					if b, err := os.ReadFile(file); err == nil && string(b) == owner {
						_ = os.Remove(file)
						_ = os.Remove(p)
					}
				}, nil
			}
			b, _ := os.ReadFile(file)
			others = append(others, strings.TrimSpace(string(b)))
		}
		if !told {
			told = true
			say("both places are taken: %q", others)
		}
		if time.Now().After(by) {
			return nil, fmt.Errorf("no place for a heavy job: %q", others)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
