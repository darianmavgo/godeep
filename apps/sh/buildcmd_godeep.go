//go:build godeep

package sh

import (
	"context"
	"errors"
)

// runHostGo: bare metal has no host go tool to run (the go command
// compiled into the kernel can't build godeep images yet).
func runHostGo(context.Context, Env, ...string) error {
	return errors.New("build: needs a host go tool; run it from godeep on a Mac or Linux host, or make image")
}
