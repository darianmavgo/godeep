package sh

import (
	"context"

	"godeep/kernel/vfs"
)

// programContext is the context a program the shell starts runs under: it
// carries the shell's volumes (vfs.FromContext), the authority a program
// such as go needs to read and write them.
func programContext(ctx context.Context, env Env) context.Context {
	if env.FS == nil {
		return ctx
	}
	return vfs.NewContext(ctx, env.FS)
}
