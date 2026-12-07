//go:build !windows && !linux && !godeep

package hosted

import (
	"context"
	"os"

	"godeep/kernel"
)

// Run boots the kernel on the host terminal.
func Run(ctx context.Context, _ bool, boot func(context.Context, kernel.Board) error) error {
	b := NewBoard()
	b.HostPID = os.Getpid()
	return boot(ctx, b)
}

// RunTray falls back to Run on non-Windows hosts.
func RunTray(ctx context.Context, boot func(context.Context, kernel.Board) error) error {
	return Run(ctx, true, boot)
}
