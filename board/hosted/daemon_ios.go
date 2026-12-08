//go:build ios && !godeep

package hosted

import (
	"context"
	"os"

	"godeep/kernel"
)

// Run boots the kernel on iOS when invoked directly; on iOS the app normally
// runs the kernel in-process via StartEmbedded and cmd/godeep-ios.
func Run(ctx context.Context, _ bool, boot func(context.Context, kernel.Board) error) error {
	b := NewBoard()
	b.HostPID = os.Getpid()
	return boot(ctx, b)
}

// RunTray falls back to Run on iOS where background daemons are not spawned.
func RunTray(ctx context.Context, boot func(context.Context, kernel.Board) error) error {
	return Run(ctx, true, boot)
}
