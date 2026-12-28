//go:build !windows

package gomium

import (
	"context"
	"os/exec"

	"github.com/darianmavgo/gomium/web/content"
)

func explorer(path string) *exec.Cmd { return exec.Command("explorer.exe", path) }

func savePath(ctx context.Context, _ uintptr, path string) (string, error) {
	return askSaveTool(ctx, path)
}

func choosePaths(ctx context.Context, _ uintptr, ask content.FileAsk) ([]string, error) {
	return askTool(ctx, ask)
}

func folderPath(ctx context.Context, _ uintptr) (string, error) { return askFolderTool(ctx) }
