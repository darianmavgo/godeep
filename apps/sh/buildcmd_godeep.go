//go:build godeep

package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/internal/kernelbuild"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
	"godeep/tools/mkimage"
)

// Where the kernel builds itself: make toolchain-sync's source tree, with
// the build cache and the results beside it.
const (
	selfVolume = "GODEEPDATA"
	selfSource = "go/godeep"
	selfOut    = "go/out"
	selfELF    = selfOut + "/godeep-applem1.elf"
	selfImage  = selfOut + "/godeep-applem1.img"
)

// buildKernel builds the Mac kernel with the go command in this kernel and
// returns the image's path.
func buildKernel(ctx context.Context, env Env, p *proc.Proc) (string, error) {
	gocmd, ok := prog.Lookup("go")
	if !ok || env.Table == nil {
		return "", errors.New("build: no go command in this kernel")
	}
	if env.FS == nil {
		return "", errors.New("build: no volumes")
	}
	vol, err := env.FS.Open(ctx, selfVolume)
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	w, ok := vol.(vfs.Writable)
	if !ok {
		return "", fmt.Errorf("build: %s: is read-only", selfVolume)
	}
	if _, err := readVFSFile(ctx, vol, selfSource+"/go.mod"); err != nil {
		return "", fmt.Errorf("build: no source tree at %s:/%s (make toolchain-sync writes it): %w", selfVolume, selfSource, err)
	}
	// Trees from before CommitFile build too: their kernel shows no commit.
	commit, _ := readVFSFile(ctx, vol, selfSource+"/"+kernelbuild.CommitFile)
	mkdirAllVFS(w, selfOut)

	board := kernelbuild.Boards["applem1"]
	ram, err := board.RAM()
	if err != nil {
		return "", err
	}
	parent := 0
	if p != nil {
		parent = p.PID
	}
	start := time.Now()
	child := env.Table.Spawn(programContext(ctx, env), parent, proc.Spec{
		Name: "go",
		Args: []string{"-C", selfVolume + ":/" + selfSource, "build", "-mod=vendor",
			"-tags", kernelbuild.BuildTags(board.Tags), "-trimpath",
			"-ldflags", board.LinkFlags("", string(commit)),
			"-o", selfVolume + ":/" + selfELF, "./cmd/godeep"},
		// The cache is on the disk: in memory it would take the heap the
		// compiler needs, and a restart would lose it.
		Env: append(kernelbuild.Env(), "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOWORK=off",
			"GOCACHE=/mnt/"+selfVolume+"/go/cache"),
		Stdout: env.out(),
		Main:   gocmd.Main,
	})
	if err := child.Wait(ctx); err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	built := time.Since(start)

	elf, err := readVFSFile(ctx, vol, selfELF)
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	img, info, err := mkimage.Image(bytes.NewReader(elf), ram)
	if err != nil {
		return "", fmt.Errorf("build: %s: %w", selfELF, err)
	}
	if err := w.WriteFile(selfImage, img); err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	out := selfVolume + ":/" + selfImage
	fmt.Fprintf(env.out(), "%s\n%s: built in %v\n", info, out, built.Round(time.Second))
	return out, nil
}
