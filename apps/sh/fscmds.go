package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"godeep/kernel/block"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

// Files: paths use macOS-style root & volume syntax ("/ram/x.wasm",
// "/Volumes/GODEEPDATA/godeep/log.txt", "/Volumes/nvme0p2/docs/a.txt").
// Volumes come from the shell's namespace (env.FS, kernel/vfs): the RAM
// filesystem "/ram" (writable) and every disk and partition under "/Volumes/",
// whose filesystem (FAT, ext2/3/4, read-only) is recognized when it's used.

func disks(env Env) map[string]block.Device { return vfs.Disks(env.Dev) }

func openPath(ctx context.Context, env Env, arg string) (fs.FS, string, error) {
	if env.FS == nil {
		return nil, "", errors.New("no filesystems")
	}
	vol, rel, isRoot, err := resolveShellPath(env, arg)
	if err != nil {
		return nil, "", err
	}
	if isRoot {
		return nil, "", fmt.Errorf("%s: is the root directory", arg)
	}
	v, err := env.FS.Open(ctx, vol)
	if err != nil {
		return nil, "", err
	}
	return v, rel, nil
}

// writable resolves a macOS-style path (/Volumes/NAME/path, /ram/path, or relative) on a writable volume.
func writable(ctx context.Context, env Env, arg string) (vfs.Writable, string, error) {
	if env.FS == nil {
		return nil, "", errors.New("no filesystems")
	}
	vol, rel, isRoot, err := resolveShellPath(env, arg)
	if err != nil {
		return nil, "", err
	}
	if isRoot {
		return nil, "", fmt.Errorf("%s: %w", arg, vfs.ErrReadOnly)
	}
	v, err := env.FS.Open(ctx, vol)
	if err != nil {
		return nil, "", err
	}
	if !vfs.IsWritable(v) {
		return nil, "", fmt.Errorf("%s: %w", arg, vfs.ErrReadOnly)
	}
	return v.(vfs.Writable), rel, nil
}

func rm(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: rm PATH...")
	}
	for _, a := range args {
		w, path, err := writable(ctx, env, a)
		if err != nil {
			return err
		}
		if err := w.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func mkdir(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var parents, verbose bool
	var paths []string
	endFlags := false
	for _, a := range args {
		if !endFlags && a == "--" {
			endFlags = true
			continue
		}
		if !endFlags && strings.HasPrefix(a, "--") {
			switch a {
			case "--parents":
				parents = true
			case "--verbose":
				verbose = true
			default:
				return fmt.Errorf("unknown option %s", a)
			}
			continue
		}
		if !endFlags && strings.HasPrefix(a, "-") && len(a) > 1 {
			for _, c := range a[1:] {
				switch c {
				case 'p':
					parents = true
				case 'v':
					verbose = true
				default:
					return fmt.Errorf("unknown option -%c", c)
				}
			}
			continue
		}
		paths = append(paths, a)
	}
	if len(paths) == 0 {
		return errors.New("usage: mkdir [-pv] PATH...")
	}
	for _, a := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		w, rel, err := writable(ctx, env, a)
		if err != nil {
			return err
		}
		if !parents {
			if err := w.Mkdir(rel); err != nil {
				return err
			}
			if verbose {
				fmt.Fprintln(env.out(), a)
			}
			continue
		}
		if err := mkdirParents(ctx, w, rel, func(dir string) {
			if verbose {
				fmt.Fprintln(env.out(), dir)
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// mkdirParents creates rel and any missing parent directories in w. Existing
// directories are left alone; an existing non-directory returns an error.
func mkdirParents(ctx context.Context, w vfs.Writable, rel string, onCreate func(string)) error {
	if rel == "." || rel == "" {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(rel, "/") {
		if err := ctx.Err(); err != nil {
			return err
		}
		if part == "" || part == "." {
			continue
		}
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		fi, err := fs.Stat(w, cur)
		if err == nil {
			if !fi.IsDir() {
				return &fs.PathError{Op: "mkdir", Path: cur, Err: errors.New("not a directory")}
			}
			continue
		}
		if err := w.Mkdir(cur); err != nil {
			if errors.Is(err, fs.ErrExist) {
				if fi2, serr := fs.Stat(w, cur); serr == nil && fi2.IsDir() {
					continue
				}
			}
			return err
		}
		if onCreate != nil {
			onCreate(cur)
		}
	}
	return nil
}

func mv(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: mv FROM TO (same volume)")
	}
	fv, from, fRoot, err := resolveShellPath(env, args[0])
	if err != nil {
		return err
	}
	tv, to, tRoot, err := resolveShellPath(env, args[1])
	if err != nil {
		return err
	}
	if fRoot || tRoot {
		return vfs.ErrReadOnly
	}
	if fv != tv {
		return errors.New("mv: across volumes: copy with cp, then rm")
	}
	w, _, err := writable(ctx, env, args[0])
	if err != nil {
		return err
	}
	return w.Rename(from, to)
}

func cp(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: cp FROM TO (e.g. cp /Volumes/GODEEPDATA/hello.txt /ram/hello.txt)")
	}
	src, from, err := openPath(ctx, env, args[0])
	if err != nil {
		return err
	}
	data, err := fs.ReadFile(src, from)
	if err != nil {
		return err
	}
	w, to, err := writable(ctx, env, args[1])
	if err != nil {
		return err
	}
	return w.WriteFile(to, data)
}

// write PATH TEXT... writes the text (and a newline) to a file.
func write(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) < 1 {
		return errors.New("usage: write PATH TEXT...")
	}
	w, path, err := writable(ctx, env, args[0])
	if err != nil {
		return err
	}
	return w.WriteFile(path, []byte(strings.Join(args[1:], " ")+"\n"))
}

// umount NAME unmounts a mounted volume (e.g. a 9P TCP mount) and closes it.
func umount(_ context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: umount NAME")
	}
	if env.FS == nil {
		return errors.New("no filesystems")
	}
	if args[0] == "ram" {
		return errors.New("cannot unmount ram")
	}
	return env.FS.Unmount(args[0])
}

func df(ctx context.Context, env Env, _ *proc.Proc, _ []string) error {
	if env.FS == nil {
		return errors.New("no filesystems")
	}
	w := table(env.out())
	fmt.Fprintln(w, "MOUNTED ON\tVOLUME\tTYPE\tLABEL\tMODE\tSIZE\tFREE")
	for _, name := range env.FS.Names(ctx) {
		v, err := env.FS.Open(ctx, name)
		if err != nil {
			continue
		}
		mode := "ro"
		if vfs.IsWritable(v) {
			mode = "rw"
		}
		total, free := "-", "-"
		if s, ok := v.(interface {
			Space() (total, free int64, err error)
		}); ok {
			if t, f, err := s.Space(); err == nil {
				total, free = size(t), size(f)
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", vfs.MountPoint(name), name, v.Type(), dash(v.Label()), mode, total, free)
	}
	return w.Flush()
}

func size(n int64) string {
	switch {
	case n >= 10<<30:
		return fmt.Sprintf("%dG", n>>30)
	case n >= 10<<20:
		return fmt.Sprintf("%dM", n>>20)
	case n >= 10<<10:
		return fmt.Sprintf("%dK", n>>10)
	}
	return strconv.FormatInt(n, 10)
}

func lsblk(ctx context.Context, env Env, _ *proc.Proc, _ []string) error {
	w := table(env.out())
	fmt.Fprintln(w, "NAME\tSIZE\tTYPE\tFS\tLABEL")
	all := disks(env)
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		d := all[n]
		parts, scheme, err := block.Partitions(ctx, d)
		kind := "disk"
		if err == nil {
			kind = "disk (" + scheme + ")"
		}
		fsType, label := "-", "-"
		if err != nil {
			if t, l, err := vfs.Identify(ctx, d); err == nil {
				fsType, label = t, l
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", n, size(block.Size(d)), kind, fsType, dash(label))
		for _, p := range parts {
			fsType, label := "-", p.Name
			if t, l, err := vfs.Identify(ctx, p); err == nil {
				fsType = t
				if l != "" {
					label = l
				}
			}
			fmt.Fprintf(w, "%sp%d\t%s\t%s\t%s\t%s\n", n, p.Index, size(block.Size(p)), p.Type, fsType, dash(label))
		}
	}
	return w.Flush()
}

func ls(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.FS == nil {
		return errors.New("no filesystems")
	}
	var targets []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			continue // accept common flags like -l, -a, -la, -h
		}
		targets = append(targets, a)
	}
	if len(targets) == 0 {
		targets = []string{"."}
	}
	for i, target := range targets {
		if len(targets) > 1 {
			if i > 0 {
				fmt.Fprintln(env.out())
			}
			fmt.Fprintf(env.out(), "%s:\n", target)
		}
		if err := lsOne(ctx, env, target); err != nil {
			return err
		}
	}
	return nil
}

func lsOne(ctx context.Context, env Env, target string) error {
	volName, rel, isRoot, err := resolveShellPath(env, target)
	if err != nil {
		return err
	}
	if isRoot {
		w := table(env.out())
		inVolumes := isVolumesDir(env.Cwd, target)
		if !inVolumes {
			fmt.Fprintf(w, "dr-xr-xr-x\t0\t-\tVolumes/\n")
		}
		for _, name := range env.FS.Names(ctx) {
			if inVolumes != vfs.IsRootVolume(name) {
				fmt.Fprintf(w, "dr-xr-xr-x\t0\t-\t%s/\n", name)
			}
		}
		return w.Flush()
	}
	f, err := env.FS.Open(ctx, volName)
	if err != nil {
		return err
	}
	st, err := fs.Stat(f, rel)
	if err != nil {
		// `ls play` for the volume play: when no file has that name here
		if errors.Is(err, fs.ErrNotExist) && !strings.ContainsAny(target, ":/") && target != "." {
			if _, verr := env.FS.Open(ctx, target); verr == nil {
				return lsOne(ctx, env, vfs.MountPoint(target))
			}
		}
		return err
	}
	if !st.IsDir() {
		fmt.Fprintf(env.out(), "%s %8s %s\n", st.Mode(), size(st.Size()), st.Name())
		return nil
	}
	ents, err := fs.ReadDir(f, rel)
	if err != nil {
		return err
	}
	w := table(env.out())
	for _, e := range ents {
		info, err := e.Info()
		if err != nil {
			return err
		}
		name := e.Name()
		switch {
		case e.IsDir():
			name += "/"
		case e.Type()&fs.ModeSymlink != 0:
			name += "@"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", info.Mode(), size(info.Size()), info.ModTime().UTC().Format("2006-01-02 15:04"), name)
	}
	return w.Flush()
}

func cat(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		in, done := env.input(ctx) // cat with no file: stdin (a pipe, or the terminal until ^D)
		defer done()
		_, err := io.Copy(env.out(), ctxReader{ctx, in})
		return err
	}
	for _, a := range args {
		f, path, err := openPath(ctx, env, a)
		if err != nil {
			return err
		}
		file, err := f.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(env.out(), ctxReader{ctx, file})
		file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// ctxReader stops a long copy when the command is killed (^C).
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
