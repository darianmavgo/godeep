package main

import (
	"fmt"
	"os"
	"strings"
)

// loadSteps reads a suite file. Blank lines and lines whose first
// non-space character is # are ignored. ${VAR} is expanded from the
// environment. Every step is CMD=>WANT (or load:CMD=>CORES).
func loadSteps(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for n, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = os.ExpandEnv(line)
		if !strings.Contains(line, "=>") {
			return nil, fmt.Errorf("%s:%d: step %q needs =>", path, n+1, line)
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no steps", path)
	}
	return out, nil
}
