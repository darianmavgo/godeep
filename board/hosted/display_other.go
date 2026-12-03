//go:build !windows && !godeep

package hosted

import (
	"context"

	"godeep/kernel"
)

// Run boots the kernel on the host. On non-Windows targets (where Gio would
// require cgo), this runs headless on the terminal.
func Run(ctx context.Context, headless bool, boot func(context.Context, kernel.Board) error) error {
	return boot(ctx, NewBoard())
}
