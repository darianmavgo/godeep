package sh

import (
	"context"
	"errors"
	"fmt"

	"godeep/fs/sqlfs"
	"godeep/kernel/block"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func init() {
	builtins["mkfs.sqlfs"] = builtin{"mkfs.sqlfs [-f] DISK [LABEL] | -ram SIZE NAME: make an SQLite filesystem on a disk or partition (erases it; -f if it holds a filesystem), or on a RAM disk mounted as NAME (until umount or reboot)", mkfsSQLFS}
}

func mkfsSQLFS(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	const usage = "usage: mkfs.sqlfs [-f] DISK [LABEL] | mkfs.sqlfs -ram SIZE NAME"
	if env.FS == nil {
		return errors.New("no filesystems")
	}
	if len(args) == 3 && args[0] == "-ram" {
		size, err := parseSize(args[1])
		if err != nil || size <= 0 {
			return fmt.Errorf("bad size %q (e.g. 64M)", args[1])
		}
		name := args[2]
		if _, err := env.FS.Open(ctx, name); err == nil {
			return fmt.Errorf("%s: already a volume", name)
		}
		f, err := sqlfs.Format(env.FS.Context(), block.NewMem(4096, uint64(size)/4096), name)
		if err != nil {
			return err
		}
		env.FS.Mount(name, f)
		fmt.Fprintf(env.out(), "%s: sqlfs on a %s RAM disk (ls %s:, umount %s)\n", name, sizeStr(size), name, name)
		return nil
	}
	force := len(args) > 0 && args[0] == "-f"
	if force {
		args = args[1:]
	}
	if len(args) < 1 || len(args) > 2 {
		return errors.New(usage)
	}
	name, label := args[0], ""
	if len(args) == 2 {
		label = args[1]
	}
	d, err := vfs.BlockVolume(ctx, env.Dev, name)
	if err != nil {
		return err
	}
	w, ok := d.(block.Writer)
	if !ok || !block.Writable(d) {
		return fmt.Errorf("%s: can't be written (read-only, or outside the write fence)", name)
	}
	if t, _, err := vfs.Identify(ctx, d); err == nil && !force {
		return fmt.Errorf("%s holds a %s filesystem: mkfs.sqlfs -f %s to erase it", name, t, name)
	}
	if _, _, err := block.Partitions(ctx, d); err == nil && !force {
		return fmt.Errorf("%s has a partition table: format a partition (lsblk), or -f to erase the disk", name)
	}
	if err := env.FS.Forget(name); err != nil { // the old filesystem, if open
		return err
	}
	f, err := sqlfs.Format(env.FS.Context(), w, label)
	if err != nil {
		return err
	}
	sb := f.Device().Superblock()
	if err := f.Close(); err != nil { // the namespace mounts it on first use
		return err
	}
	fmt.Fprintf(env.out(), "%s: sqlfs, %s database region, %s WAL region (ls %s:)\n",
		name, sizeStr(int64(sb.DBCapacity)), sizeStr(int64(sb.WALCapacity)), name)
	return nil
}

func sizeStr(n int64) string {
	switch {
	case n >= 1<<30 && n%(1<<30) == 0:
		return fmt.Sprintf("%dG", n>>30)
	case n >= 1<<20:
		return fmt.Sprintf("%dM", n>>20)
	}
	return fmt.Sprintf("%dK", n>>10)
}
