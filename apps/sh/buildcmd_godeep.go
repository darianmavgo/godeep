//go:build godeep

package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"godeep/fs/joinfs"
	"godeep/fs/zipfs"
	"godeep/internal/kernelbuild"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
	"godeep/tools/mkimage"
)

// Where the kernel builds itself: the source from make toolchain-sync, one
// archive read in place or a directory tree, with the build cache and the
// results beside it. A checkout can be anywhere.
const (
	selfArchive = "go/src.zip"
	selfMount   = "gosrc" // the archive, while a build reads it
	selfVolume  = "GODEEPDATA"
	selfSource  = "go/godeep"
	selfOut     = "go/out"
	selfELF     = "/tmp/godeep-applem1.elf" // in memory: only the image is kept
	selfImage   = selfOut + "/godeep-applem1.img"
)

// kernelSource is godeep's source as a build reads it.
type kernelSource struct {
	at     string   // VOLUME:/DIR of the module
	env    []string // GOROOT, if it is the source's own
	commit string
	close  func()
}

// openSource finds the source: the checkout the shell is in, with the
// archive's modules, else the archive, else the tree in GODEEPDATA:/go/godeep.
func openSource(ctx context.Context, env Env, vol vfs.Volume) (*kernelSource, error) {
	var archive *zipfs.FS
	b, err := readVFSFile(ctx, vol, selfArchive)
	if err == nil {
		if !env.FS.CanMount() {
			return nil, errors.New("build: this shell can't mount volumes")
		}
		if archive, err = zipfs.New(bytes.NewReader(b), int64(len(b)), selfMount); err != nil {
			return nil, fmt.Errorf("build: %s:/%s: %w", selfVolume, selfArchive, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("build: %s:/%s: %w", selfVolume, selfArchive, err)
	}
	var mounted vfs.Volume
	var commit string
	if repo, err := openVFSGitRepo(ctx, env, "."); err == nil && repo.wt != nil {
		in, err := env.FS.Open(ctx, repo.vol)
		if err != nil {
			return nil, err
		}
		if isGodeepSource(in, repo.root) {
			if archive == nil {
				return nil, fmt.Errorf("build: a checkout needs the modules in %s:/%s (make toolchain-sync TOOLCHAIN_DIR=.../src.zip writes it)", selfVolume, selfArchive)
			}
			parts, err := checkoutParts(archive, in, repo.root)
			if err != nil {
				return nil, fmt.Errorf("build: %s:/%s: %w (one from before checkouts could be built: write it again)", selfVolume, selfArchive, err)
			}
			mounted = joinfs.New(selfMount, parts)
			if head, err := repo.r.Head(); err == nil {
				commit = head.Hash().String()[:8]
			}
			fmt.Fprintf(env.out(), "build: the checkout %s:/%s at %s\n", repo.vol, repo.root, commit)
		}
	}
	if mounted == nil && archive != nil {
		mounted = archive
	}
	if mounted == nil {
		if !isGodeepSource(vol, selfSource) {
			return nil, fmt.Errorf("build: no source at %s:/%s or /%s (make toolchain-sync writes it)", selfVolume, selfArchive, selfSource)
		}
		c, _ := readVFSFile(ctx, vol, selfSource+"/"+kernelbuild.CommitFile)
		// go finds GODEEPDATA:/go/root itself.
		return &kernelSource{at: selfVolume + ":/" + selfSource, commit: string(c), close: func() {}}, nil
	}
	if commit == "" {
		c, _ := readVFSFile(ctx, mounted, "godeep/"+kernelbuild.CommitFile)
		commit = string(c)
	}
	env.FS.Mount(selfMount, mounted)
	return &kernelSource{at: selfMount + ":/godeep", env: []string{"GOROOT=/mnt/" + selfMount + "/root"}, commit: commit,
		close: func() { env.FS.Unmount(selfMount) }}, nil
}

// sourceGo runs the go command in this kernel on the source. The build cache
// is on the disk: in memory it would take the heap the compiler needs, and a
// restart would lose it.
func sourceGo(ctx context.Context, env Env, p *proc.Proc, src *kernelSource, goEnv []string, args ...string) error {
	gocmd, ok := prog.Lookup("go")
	if !ok || env.Table == nil {
		return errors.New("build: no go command in this kernel")
	}
	parent := 0
	if p != nil {
		parent = p.PID
	}
	goEnv = append(append(goEnv, src.env...), "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOWORK=off",
		"GOCACHE=/mnt/"+selfVolume+"/go/cache")
	return env.Table.Spawn(programContext(ctx, env), parent, proc.Spec{
		Name:   "go",
		Args:   append([]string{"-C", src.at}, args...),
		Env:    goEnv,
		Stdout: env.out(),
		Main:   gocmd.Main,
	}).Wait(ctx)
}

func selfDisk(ctx context.Context, env Env) (vfs.Writable, error) {
	if env.FS == nil {
		return nil, errors.New("build: no volumes")
	}
	vol, err := env.FS.Open(ctx, selfVolume)
	if err != nil {
		return nil, fmt.Errorf("build: %w", err)
	}
	w, ok := vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(vol) {
		return nil, fmt.Errorf("build: %s: is read-only", selfVolume)
	}
	return w, nil
}

// reportMemory prints the kernel's memory every 30 seconds until stop is
// called: if the machine runs out, its log says how the build got there.
func reportMemory(ctx context.Context, env Env, p *proc.Proc, start time.Time) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	if p == nil {
		return cancel
	}
	p.Go(func(context.Context) {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				fmt.Fprintf(env.out(), "build: %v, heap %d MB, %d MB from the system\n", time.Since(start).Round(time.Second), m.HeapInuse>>20, m.Sys>>20)
			}
		}
	})
	return cancel
}

// testSource runs go test on the source's packages, as WebAssembly.
func testSource(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	vol, err := selfDisk(ctx, env)
	if err != nil {
		return err
	}
	src, err := openSource(ctx, env, vol)
	if err != nil {
		return err
	}
	defer src.close()
	return sourceGo(ctx, env, p, src, nil, append([]string{"test", "-mod=vendor"}, args...)...)
}

// buildKernel builds the Mac kernel with the go command in this kernel and
// returns the image's path.
func buildKernel(ctx context.Context, env Env, p *proc.Proc) (string, error) {
	vol, err := selfDisk(ctx, env)
	if err != nil {
		return "", err
	}
	src, err := openSource(ctx, env, vol)
	if err != nil {
		return "", err
	}
	defer src.close()
	mkdirAllVFS(vol, selfOut)

	board := kernelbuild.Boards["applem1"]
	ram, err := board.RAM()
	if err != nil {
		return "", err
	}
	start := time.Now()
	// The link has over 1 GB in use. Collecting at half as much again, not
	// twice, leaves room for the rest of the kernel.
	if old := debug.SetGCPercent(50); old != 50 {
		defer debug.SetGCPercent(old)
	}
	stop := reportMemory(ctx, env, p, start)
	defer stop()
	err = sourceGo(ctx, env, p, src, kernelbuild.Env(), "build", "-mod=vendor",
		"-tags", kernelbuild.BuildTags(board.Tags), "-trimpath",
		"-gcflags", kernelbuild.CompileFlags,
		"-ldflags", board.LinkFlags("", src.commit),
		"-o", selfELF, "./cmd/godeep")
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	stop()
	linked := time.Since(start)

	defer os.Remove(selfELF)
	elf, err := os.ReadFile(selfELF)
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	img, info, err := mkimage.Image(bytes.NewReader(elf), ram)
	if err != nil {
		return "", fmt.Errorf("build: %s: %w", selfELF, err)
	}
	if err := vol.WriteFile(selfImage, img); err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	out := selfVolume + ":/" + selfImage
	fmt.Fprintf(env.out(), "%s\n%s: built in %v (compiled and linked in %v)\n", info, out, time.Since(start).Round(time.Second), linked.Round(time.Second))
	return out, nil
}
