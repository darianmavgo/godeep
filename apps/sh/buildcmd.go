package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/goboot/netslot"
	"godeep/pkg/gooutside"
)

// build is one command on every target (skill one-app). Hosted, the host's
// go tool builds the checkout; on bare metal the go command in this kernel
// builds the source tree on GODEEPDATA (buildcmd_godeep.go).
func init() {
	builtins["build"] = builtin{
		"build image | install | push | test PACKAGE...: build the Mac kernel (BOARD=applem1). install also makes this machine's next start use it, once: the start after that is the installed version again; push sends it to the peer and reboots that; test runs go test. In a checkout it builds that",
		buildCmd,
	}
}

func buildCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if len(args) > 1 && args[0] == "test" {
		return testSource(ctx, env, p, args[1:])
	}
	if len(args) != 1 || (args[0] != "image" && args[0] != "install" && args[0] != "push") {
		return errors.New("usage: build image | build install | build push | build test PACKAGE...")
	}
	img, err := buildKernel(ctx, env, p)
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		return tryInstall(ctx, env, img)
	case "push":
		return targetCmd(ctx, env, p, []string{"push", "-reboot", img})
	}
	return nil
}

// tryInstall has GoBoot start img once, at the next restart. GoBoot removes
// the request before it starts the kernel, so whatever happens to that one,
// the start after it is the installed version (pkg/goboot/netslot TryOnce).
func tryInstall(ctx context.Context, env Env, img string) error {
	if env.FS == nil {
		return errors.New("build install: no volumes")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return fmt.Errorf("build install: %w", err)
	}
	w, ok := vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(vol) {
		return errors.New("build install: GODEEPDATA is read-only")
	}
	raw, err := readVolPath(ctx, env.FS, resolveShellArgPath(env, img))
	if err != nil {
		return fmt.Errorf("build install: read %s: %w", img, err)
	}
	gz, _, err := gooutside.GzipImage(raw)
	if err != nil {
		return fmt.Errorf("build install: %w", err)
	}
	return writeTry(w, gz, env.out())
}

// writeTry writes the image and then the request to start it, never a
// request for an image that is not all there.
func writeTry(w vfs.Writable, gz []byte, out io.Writer) error {
	if err := w.Remove(netslot.TryOnceRel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("build install: %w", err)
	}
	mkdirAllVFS(w, path.Dir(netslot.TryImageRel))
	if err := w.WriteFile(netslot.TryImageRel, gz); err != nil {
		return fmt.Errorf("build install: %w", err)
	}
	if err := w.WriteFile(netslot.TryOnceRel, netslot.FormatTryOnce(netslot.TryOnce{})); err != nil {
		return fmt.Errorf("build install: %w", err)
	}
	fmt.Fprintf(out, "GODEEPDATA:/%s: the next restart starts it, once. The restart after that goes back to the installed version.\n", netslot.TryImageRel)
	return nil
}
