// Package anylinuxfs provides a pure-Go (CGO_ENABLED=0) CLI for discovering
// attached macOS disks and partitions, probing filesystem superblocks directly,
// browsing and copying files via io/fs.FS, and orchestrating localhost NFSv3
// mounts on macOS.
package anylinuxfs

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
)

// Main is the command entrypoint wired into cmd/godeep/main_hosted.go.
func Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := Run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "anylinuxfs:", err)
		os.Exit(1)
	}
}

// Run executes the anylinuxfs CLI with the given arguments and output writers.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		writeUsage(stderr)
		return errors.New("missing subcommand")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list":
		return cmdList(ctx, rest, stdout, stderr)
	case "probe":
		return cmdProbe(rest, stdout, stderr)
	case "ls":
		return cmdLS(rest, stdout, stderr)
	case "cat":
		return cmdCat(rest, stdout, stderr)
	case "cp":
		return cmdCP(rest, stdout, stderr)
	case "mount":
		return cmdMount(ctx, rest, stdout, stderr)
	case "status":
		return cmdStatus(rest, stdout, stderr)
	case "unmount":
		return cmdUnmount(rest, stdout, stderr)
	case "help", "-h", "--help":
		writeUsage(stdout)
		return nil
	default:
		writeUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", sub)
	}
}

func writeUsage(w io.Writer) {
	fmt.Fprintln(w, `usage: anylinuxfs <subcommand> [options] [args]

subcommands:
  list                                              list attached disks and partitions (macOS)
  probe [--offset BYTES] <device-or-image>          identify filesystem superblock or partition table
  ls [--subvol NAME] [--offset BYTES] <dev> [path]  list files or directories directly
  cat [--subvol NAME] [--offset BYTES] <dev> <path> print a file to stdout
  cp [--subvol NAME] [--offset BYTES] [-r] <dev> <src> <local-dst>
                                                    copy a file or directory tree to the host
  mount [--subvol NAME] [--name LABEL] [--mountpoint DIR] [--offset BYTES] [--foreground] <dev>
                                                    mount via localhost NFSv3 (macOS)
  status                                            list active anylinuxfs mounts
  unmount <mountpoint-or-device-or-all>             unmount active volume(s)`)
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("anylinuxfs "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

type int64Flag int64

func (f *int64Flag) String() string { return strconv.FormatInt(int64(*f), 10) }
func (f *int64Flag) Set(s string) error {
	v, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		return err
	}
	if v < 0 {
		return errors.New("offset must be non-negative")
	}
	*f = int64Flag(v)
	return nil
}

func cmdList(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("list", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("list takes no positional arguments")
	}
	dl, err := ListDisks(ctx)
	if err != nil {
		return err
	}
	return WriteDiskList(stdout, dl)
}

func cmdProbe(args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("probe", stderr)
	var offset int64Flag
	flags.Var(&offset, "offset", "byte offset to start probing")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("usage: probe [--offset BYTES] <device-or-image>")
	}
	target := flags.Arg(0)
	r, f, err := openDevice(target)
	if err != nil {
		return err
	}
	defer f.Close()

	size := int64(-1)
	if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
		size = st.Size()
		if int64(offset) > 0 {
			if size >= int64(offset) {
				size -= int64(offset)
			} else {
				size = 0
			}
		}
	}
	sub, err := newOffsetReaderAt(r, int64(offset))
	if err != nil {
		return err
	}
	info := ProbeWithSize(sub, size)

	fmt.Fprintf(stdout, "type: %s\n", info.Type)
	if info.Label != "" {
		fmt.Fprintf(stdout, "label: %s\n", info.Label)
	}
	if info.Version > 0 {
		fmt.Fprintf(stdout, "version: %d\n", info.Version)
	}
	if info.Encrypted {
		fmt.Fprintln(stdout, "encrypted: true")
	}
	if info.Message != "" {
		fmt.Fprintf(stdout, "note: %s\n", info.Message)
	}
	if len(info.Volumes) > 0 {
		fmt.Fprintln(stdout, "volumes:")
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  INDEX\tNAME\tROLE\tENCRYPTED")
		for _, v := range info.Volumes {
			fmt.Fprintf(tw, "  %d\t%s\t%#x\t%v\n", v.Index, dashIfEmpty(v.Name), v.Role, v.Encrypted)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if len(info.Partitions) > 0 {
		fmt.Fprintln(stdout, "partitions:")
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  INDEX\tTYPE\tOFFSET\tSIZE\tNAME\tUUID")
		for _, p := range info.Partitions {
			byteOff := int64(p.Start) * int64(p.BlockSize)
			byteSize := int64(p.Count) * int64(p.BlockSize)
			fmt.Fprintf(tw, "  %d\t%s\t%d\t%s\t%s\t%s\n",
				p.Index, p.Type, byteOff, FormatBytes(byteSize), dashIfEmpty(p.Name), dashIfEmpty(p.UUID))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	return nil
}

func cmdLS(args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("ls", stderr)
	subvol := flags.String("subvol", "", "subvolume or APFS volume name")
	var offset int64Flag
	flags.Var(&offset, "offset", "byte offset of the partition within the device or image")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() < 1 || flags.NArg() > 2 {
		return errors.New("usage: ls [--subvol NAME] [--offset BYTES] <device-or-image> [path]")
	}
	target := flags.Arg(0)
	relArg := "."
	if flags.NArg() == 2 {
		relArg = flags.Arg(1)
	}
	cleanPath, err := cleanFSPath(relArg)
	if err != nil {
		return err
	}

	r, f, err := openDevice(target)
	if err != nil {
		return err
	}
	defer f.Close()

	fsys, _, err := OpenFS(r, OpenOptions{Subvol: *subvol, Offset: int64(offset)})
	if err != nil {
		return err
	}

	st, err := fs.Stat(fsys, cleanPath)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	if !st.IsDir() {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n",
			st.Mode(), st.Size(), st.ModTime().UTC().Format("2006-01-02 15:04"), st.Name())
		return tw.Flush()
	}
	entries, err := fs.ReadDir(fsys, cleanPath)
	if err != nil {
		return err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			fmt.Fprintf(tw, "%s\t-\t-\t%s\n", e.Type(), e.Name())
			continue
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n",
			info.Mode(), info.Size(), info.ModTime().UTC().Format("2006-01-02 15:04"), e.Name())
	}
	return tw.Flush()
}

func cmdCat(args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("cat", stderr)
	subvol := flags.String("subvol", "", "subvolume or APFS volume name")
	var offset int64Flag
	flags.Var(&offset, "offset", "byte offset of the partition within the device or image")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 2 {
		return errors.New("usage: cat [--subvol NAME] [--offset BYTES] <device-or-image> <path>")
	}
	cleanPath, err := cleanFSPath(flags.Arg(1))
	if err != nil {
		return err
	}

	r, f, err := openDevice(flags.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()

	fsys, _, err := OpenFS(r, OpenOptions{Subvol: *subvol, Offset: int64(offset)})
	if err != nil {
		return err
	}
	src, err := fsys.Open(cleanPath)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	if st.IsDir() {
		return fmt.Errorf("anylinuxfs: %s is a directory", cleanPath)
	}
	_, err = io.Copy(stdout, src)
	return err
}

func cmdCP(args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("cp", stderr)
	subvol := flags.String("subvol", "", "subvolume or APFS volume name")
	recursive := flags.Bool("r", false, "copy directories recursively")
	var offset int64Flag
	flags.Var(&offset, "offset", "byte offset of the partition within the device or image")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 3 {
		return errors.New("usage: cp [--subvol NAME] [--offset BYTES] [-r] <device-or-image> <src-path> <local-dst>")
	}
	srcPath, err := cleanFSPath(flags.Arg(1))
	if err != nil {
		return err
	}
	localDst := flags.Arg(2)

	r, f, err := openDevice(flags.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()

	fsys, _, err := OpenFS(r, OpenOptions{Subvol: *subvol, Offset: int64(offset)})
	if err != nil {
		return err
	}
	return copyFromFS(fsys, srcPath, localDst, *recursive, stderr)
}

func copyFromFS(fsys fs.FS, srcPath, localDst string, recursive bool, stderr io.Writer) error {
	info, err := fs.Stat(fsys, srcPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		dst := localDst
		if dstInfo, err := os.Stat(localDst); err == nil && dstInfo.IsDir() {
			dst = filepath.Join(localDst, path.Base(srcPath))
		}
		return copyFileFromFS(fsys, srcPath, dst, info.Mode())
	}
	if !recursive {
		return fmt.Errorf("anylinuxfs: %s is a directory (use -r to copy recursively)", srcPath)
	}

	dstRoot := localDst
	if srcPath != "." {
		if dstInfo, err := os.Stat(localDst); err == nil && dstInfo.IsDir() {
			dstRoot = filepath.Join(localDst, path.Base(srcPath))
		}
	}
	if err := os.MkdirAll(dstRoot, 0o755); err != nil {
		return err
	}

	return fs.WalkDir(fsys, srcPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		var rel string
		if srcPath == "." {
			rel = p
		} else {
			rel = strings.TrimPrefix(p, srcPath)
			rel = strings.TrimPrefix(rel, "/")
		}
		if rel == "" || rel == "." {
			return nil
		}
		localRel := filepath.FromSlash(rel)
		if !filepath.IsLocal(localRel) {
			return fmt.Errorf("anylinuxfs: refusing unsafe path %q", p)
		}
		target := filepath.Join(dstRoot, localRel)

		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			linkTarget, err := fs.ReadLink(fsys, p)
			if err != nil {
				fmt.Fprintf(stderr, "anylinuxfs: skipping symlink %s: %v\n", p, err)
				return nil
			}
			_ = os.Remove(target)
			return os.Symlink(linkTarget, target)
		}
		mode := fs.FileMode(0o644)
		if fi, err := d.Info(); err == nil {
			mode = fi.Mode()
		}
		return copyFileFromFS(fsys, p, target, mode)
	})
}

func copyFileFromFS(fsys fs.FS, srcPath, dstPath string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	src, err := fsys.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	perm := (mode.Perm() & 0o777) | 0o600
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func cmdMount(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("mount", stderr)
	subvol := flags.String("subvol", "", "subvolume or APFS volume name")
	name := flags.String("name", "", "volume label under /Volumes")
	mountpoint := flags.String("mountpoint", "", "explicit mountpoint directory")
	foreground := flags.Bool("foreground", false, "stay in foreground until SIGINT/SIGTERM or unmount")
	var offset int64Flag
	flags.Var(&offset, "offset", "byte offset of the partition within the device or image")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("usage: mount [--subvol NAME] [--name LABEL] [--mountpoint DIR] [--offset BYTES] [--foreground] <device-or-image>")
	}
	return runMount(ctx, mountConfig{
		Device:     flags.Arg(0),
		Subvol:     *subvol,
		Label:      *name,
		Mountpoint: *mountpoint,
		Offset:     int64(offset),
		Foreground: *foreground,
	}, stdout, stderr)
}

func cmdStatus(args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("status", stderr)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("status takes no positional arguments")
	}
	mounts, err := queryStatus(controlDir())
	if err != nil {
		return err
	}
	if len(mounts) == 0 {
		fmt.Fprintln(stdout, "no active anylinuxfs mounts")
		return nil
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE\tFS\tSUBVOL\tLABEL\tMOUNTPOINT\tPORT\tPID\tMOUNTED AT")
	for _, m := range mounts {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n",
			m.Device,
			m.FSType,
			dashIfEmpty(m.Subvol),
			dashIfEmpty(m.Label),
			m.Mountpoint,
			m.Port,
			m.PID,
			m.MountedAt.UTC().Format("2006-01-02T15:04:05Z"),
		)
	}
	return tw.Flush()
}

func cmdUnmount(args []string, stdout, stderr io.Writer) error {
	flags := newFlagSet("unmount", stderr)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("usage: unmount <mountpoint-or-device-or-all>")
	}
	target := flags.Arg(0)
	mounts, err := queryStatus(controlDir())
	if err != nil {
		return err
	}

	absTarget := target
	if target != "all" {
		if a, err := filepath.Abs(target); err == nil {
			absTarget = a
		}
	}

	matched := 0
	var firstErr error
	for _, m := range mounts {
		if target == "all" || m.Mountpoint == target || m.Mountpoint == absTarget || m.Device == target || m.Label == target {
			matched++
			if err := requestUnmount(m.SocketPath); err != nil {
				fmt.Fprintf(stderr, "anylinuxfs: unmount %s: %v\n", m.Mountpoint, err)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			fmt.Fprintf(stdout, "unmounted %s\n", m.Mountpoint)
		}
	}
	if matched > 0 {
		return firstErr
	}
	if target == "all" {
		fmt.Fprintln(stdout, "no active anylinuxfs mounts")
		return nil
	}
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("anylinuxfs: no active mount matching %q", target)
	}
	if err := runDiskutilUnmount(target); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "unmounted %s\n", target)
	return nil
}

func cleanFSPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." {
		return ".", nil
	}
	cleaned := path.Clean(p)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || !fs.ValidPath(cleaned) {
		return "", fmt.Errorf("anylinuxfs: invalid path %q", p)
	}
	return cleaned, nil
}
