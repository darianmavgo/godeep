//go:build !godeep

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The threads that work on this PC share places for heavy jobs: a folder is
// taken by making it, and owner.txt in it says by whom.
const places = 2

func placesDir() string { return filepath.Join(os.TempDir(), "godeep-heavy") }

// queueName is this thread's line in queue.txt, which holds the order in which
// the threads take a free place, one name a line.
const queueName = "mac"

func queueLines(text string) (out []string) {
	for l := range strings.Lines(text) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// inQueue adds this thread at the end if it has no line, and reports whether
// it is the first.
func inQueue(file string) (bool, error) {
	b, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	q := queueLines(string(b))
	if !slices.Contains(q, queueName) {
		f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return false, err
		}
		if len(b) > 0 && b[len(b)-1] != '\n' {
			_, _ = f.WriteString("\n")
		}
		_, err = f.WriteString(queueName + "\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return len(q) == 0, err
	}
	return q[0] == queueName, nil
}

// leaveQueue takes this thread's first line out.
func leaveQueue(file string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	q := queueLines(string(b))
	i := slices.Index(q, queueName)
	if i < 0 {
		return nil
	}
	text := strings.Join(slices.Delete(q, i, i+1), "\n")
	if text != "" {
		text += "\n"
	}
	return os.WriteFile(file, []byte(text), 0o644)
}

// place waits for a place and returns what gives it back. Another thread's is
// never touched, however old it is.
func place(ctx context.Context, wait time.Duration) (leave func(), err error) {
	dir := placesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	owner := fmt.Sprintf("Deploy and confirm Godeep on Mac, macround %d, %s\n", os.Getpid(), time.Now().Format(time.ANSIC))
	queue := filepath.Join(dir, "queue.txt")
	told := false
	for by := time.Now().Add(wait); ; {
		var others []string
		first, err := inQueue(queue)
		if err != nil {
			return nil, err
		}
		if !first {
			b, _ := os.ReadFile(queue)
			others = append(others, "queue: "+strings.Join(queueLines(string(b)), ", "))
		}
		for i := 1; first && i <= places; i++ {
			p := filepath.Join(dir, fmt.Sprint(i))
			file := filepath.Join(p, "owner.txt")
			if os.Mkdir(p, 0o755) == nil {
				if err := os.WriteFile(file, []byte(owner), 0o644); err != nil {
					return nil, err
				}
				if err := leaveQueue(queue); err != nil {
					say("still in the queue: %v", err)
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
			say("waiting for a place: %q", others)
		}
		if time.Now().After(by) {
			_ = leaveQueue(queue)
			return nil, fmt.Errorf("no place for a heavy job: %q", others)
		}
		select {
		case <-ctx.Done():
			_ = leaveQueue(queue)
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
