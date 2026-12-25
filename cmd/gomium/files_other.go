//go:build !windows

package gomium

import (
	"context"
	"os/exec"

	"godeep/pkg/web/content"
)

func explorer(path string) *exec.Cmd { return exec.Command("explorer.exe", path) }

func choosePaths(ctx context.Context, _ uintptr, ask content.FileAsk) ([]string, error) {
	return askTool(ctx, ask)
}
