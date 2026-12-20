//go:build darwin

package nfs3

// TestMacOSMount mounts a Server with the macOS kernel NFS client, the
// client this package exists for, and reads the tree back through it. It
// needs a host that lets this user mount (or root), so it runs only with
// NFS3_MOUNT=1:
//
//	NFS3_MOUNT=1 go test -run TestMacOSMount -v ./pkg/nfs3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMacOSMount(t *testing.T) {
	if os.Getenv("NFS3_MOUNT") != "1" {
		t.Skip("set NFS3_MOUNT=1 to mount with the macOS NFS client")
	}
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "dir", "sub"), 0o755))
	must(os.WriteFile(filepath.Join(src, "hello.txt"), []byte(helloData), 0o644))
	must(os.WriteFile(filepath.Join(src, "big.bin"), bigData(), 0o644))
	must(os.WriteFile(filepath.Join(src, "dir", "sub", "b.txt"), []byte("BB"), 0o644))
	for i := range manyFiles {
		must(os.WriteFile(filepath.Join(src, "dir", fmt.Sprintf("f%03d.txt", i)), []byte(fmt.Sprint(i)), 0o644))
	}
	must(os.Symlink("hello.txt", filepath.Join(src, "link")))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- NewServer(os.DirFS(src), Options{}).Serve(ctx, ln) }()
	defer func() {
		cancel()
		if err := <-served; !errors.Is(err, context.Canceled) {
			t.Errorf("Serve = %v", err)
		}
	}()

	mnt := t.TempDir()
	opts := fmt.Sprintf("rdonly,soft,intr,timeo=10,retrans=2,nolocks,vers=3,tcp,noresvport,port=%d,mountport=%d", port, port)
	out, err := exec.Command("/sbin/mount_nfs", "-o", opts, "127.0.0.1:/", mnt).CombinedOutput()
	if err != nil {
		t.Fatalf("mount_nfs -o %s: %v\n%s", opts, err, out)
	}
	defer func() {
		out, err := exec.Command("/sbin/umount", mnt).CombinedOutput()
		if err != nil {
			t.Logf("umount: %v %s; forcing", err, out)
			exec.Command("/usr/sbin/diskutil", "unmount", "force", mnt).Run()
		}
	}()

	// The same tree, names, sizes, types and contents.
	var seen int
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		mp := filepath.Join(mnt, rel)
		want, err := os.Lstat(p)
		if err != nil {
			return err
		}
		got, err := os.Lstat(mp)
		if err != nil {
			return fmt.Errorf("through mount: %w", err)
		}
		if got.Mode().Type() != want.Mode().Type() || (want.Mode().IsRegular() && got.Size() != want.Size()) {
			return fmt.Errorf("%s: mount %v %d, source %v %d", rel, got.Mode(), got.Size(), want.Mode(), want.Size())
		}
		if want.Mode().IsRegular() {
			a, _ := os.ReadFile(p)
			b, err := os.ReadFile(mp)
			if err != nil || !bytes.Equal(a, b) {
				return fmt.Errorf("%s: contents differ (%v)", rel, err)
			}
		}
		seen++
		return nil
	})
	must(err)
	if seen < manyFiles+5 {
		t.Fatalf("walked %d files", seen)
	}
	if ents, err := os.ReadDir(filepath.Join(mnt, "dir")); err != nil || len(ents) != manyFiles+1 {
		t.Fatalf("ReadDir(dir) = %d entries, %v", len(ents), err)
	}
	if target, err := os.Readlink(filepath.Join(mnt, "link")); err != nil || target != "hello.txt" {
		t.Fatalf("Readlink = %q, %v", target, err)
	}
	if err := os.WriteFile(filepath.Join(mnt, "new.txt"), []byte("x"), 0o644); err == nil {
		t.Fatalf("write through read-only mount succeeded")
	} else if !strings.Contains(err.Error(), "read-only") {
		t.Logf("write refused: %v", err)
	}
}
