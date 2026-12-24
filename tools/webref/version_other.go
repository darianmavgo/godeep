//go:build !windows

package webref

import (
	"context"
	"os/exec"
	"regexp"
	"time"
)

var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+\.\d+`)

func versionOf(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	return versionRe.FindString(string(out)), err
}
