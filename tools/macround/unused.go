//go:build !godeep

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// unusedFile holds what the last look of idle saw, so that a watcher that runs
// next to the tests (idle -for 6h) saves the install its wait.
var unusedFile = filepath.Join("bin", "deploy", "macround-unused.json")

// seen is a state of the Mac that has lasted from Since to At.
type seen struct {
	State     string
	Since, At time.Time
}

// gap is how long nobody may have looked for the time to go on counting: looks
// come every 15 s, and what somebody does changes the state for good.
const gap = 90 * time.Second

// since is from when on the Mac has been as state says, at now.
func (s seen) since(state string, now time.Time) time.Time {
	if s.State != state || now.Sub(s.At) > gap || s.At.After(now) || s.Since.After(s.At) {
		return now
	}
	return s.Since
}

func lastSeen() (s seen) {
	if b, err := os.ReadFile(unusedFile); err == nil && json.Unmarshal(b, &s) != nil {
		return seen{}
	}
	return s
}

func (s seen) keep() {
	if b, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(unusedFile, b, 0o600)
	}
}
