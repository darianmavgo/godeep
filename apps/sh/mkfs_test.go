package sh

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
)

var (
	registerSQLDisk sync.Once
	sqlDisk         atomic.Pointer[block.Mem] // this run's disk (the driver is registered once)
)

// mkfs.sqlfs on a disk, then the ordinary file commands on it; reformat
// needs -f and drops the old mount; a RAM disk mounts under its name.
func TestMkfsSQLFS(t *testing.T) {
	sqlDisk.Store(block.NewMem(4096, (64<<20)/4096))
	registerSQLDisk.Do(func() {
		dev.Register(dev.Driver{Compatible: "test,sqldisk", Run: func(ctx context.Context, d *dev.Device) error {
			d.Ready(sqlDisk.Load())
			<-ctx.Done()
			return nil
		}})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := dev.NewManager(proc.NewTable(), nil, nil)
	m.Start(ctx, []dev.Node{{Name: "nvme1", Compatible: "test,sqldisk"}})
	if _, err := m.Get(ctx, "nvme1"); err != nil {
		t.Fatal(err)
	}
	out := &syncBuf{}
	term := tty.New(make(chan byte), out, false)
	defer term.Close()
	ns := vfs.New(ctx, m)
	ns.Mount("ram", memfs.New("ram"))
	env := Env{TTY: term, Dev: m, FS: ns}
	run := func(cmd string, args ...string) string {
		t.Helper()
		before := len(out.String())
		if err := builtins[cmd].run(ctx, env, nil, args); err != nil {
			t.Fatalf("%s %v: %v", cmd, args, err)
		}
		return out.String()[before:]
	}
	fails := func(cmd string, args ...string) {
		t.Helper()
		if err := builtins[cmd].run(ctx, env, nil, args); err == nil {
			t.Fatalf("%s %v: no error", cmd, args)
		}
	}

	if s := run("mkfs.sqlfs", "nvme1", "DATA"); !strings.Contains(s, "nvme1: sqlfs") {
		t.Fatalf("mkfs: %q", s)
	}
	if s := run("lsblk"); !strings.Contains(s, "sqlfs") || !strings.Contains(s, "DATA") {
		t.Fatalf("lsblk:\n%s", s)
	}
	run("mkdir", "nvme1:/notes")
	run("write", "nvme1:/notes/a.txt", "hello", "sqlfs")
	if s := run("cat", "nvme1:/notes/a.txt"); s != "hello sqlfs\n" {
		t.Fatalf("cat: %q", s)
	}
	run("mv", "nvme1:/notes/a.txt", "nvme1:/b.txt")
	if s := run("ls", "nvme1:/"); !strings.Contains(s, "b.txt") || !strings.Contains(s, "notes/") {
		t.Fatalf("ls:\n%s", s)
	}
	run("rm", "nvme1:/notes")
	if s := run("df"); !strings.Contains(s, "nvme1") {
		t.Fatalf("df:\n%s", s)
	}

	// it holds a filesystem now: a second mkfs needs -f, which wipes it
	fails("mkfs.sqlfs", "nvme1")
	run("mkfs.sqlfs", "-f", "nvme1", "FRESH")
	if s := run("ls", "nvme1:/"); strings.Contains(s, "b.txt") {
		t.Fatalf("reformatted disk still lists the old file:\n%s", s)
	}

	// a RAM disk mounted under its name
	run("mkfs.sqlfs", "-ram", "16M", "scratch")
	run("write", "scratch:/x", "in ram")
	if s := run("cat", "scratch:/x"); s != "in ram\n" {
		t.Fatalf("cat scratch: %q", s)
	}
	fails("mkfs.sqlfs", "-ram", "16M", "scratch")
	fails("mkfs.sqlfs", "-ram", "1M", "tiny")
	run("umount", "scratch")
	fails("cat", "scratch:/x")
}
