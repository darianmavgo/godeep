package kernel

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"godeep/apps/sh"
	"godeep/fs/memfs"
	"godeep/kernel/cap"
	"godeep/kernel/input"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/net/hostnet"
)

func TestPutFile(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("ram")
	ns.Mount("ram", ram)

	img := bytes.Repeat([]byte("godeep "), 100000)
	if err := putFile(ctx, ns, "ram:/godeep/latest/Image.gz", bytes.NewReader(img)); err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(ram, "godeep/latest/Image.gz")
	if err != nil || !bytes.Equal(got, img) {
		t.Fatalf("read back %d bytes (%v)", len(got), err)
	}
	if _, err := fs.Stat(ram, "godeep/latest/Image.gz.part"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the .part file is left: %v", err)
	}
	// a second put replaces it
	if err := putFile(ctx, ns, "ram:/godeep/latest/Image.gz", strings.NewReader("new")); err != nil {
		t.Fatal(err)
	}
	if got, _ := fs.ReadFile(ram, "godeep/latest/Image.gz"); string(got) != "new" {
		t.Fatalf("got %q after replacing", got)
	}
	// a failed copy leaves the old file and no .part
	if err := putFile(ctx, ns, "ram:/godeep/latest/Image.gz", failing{}); err == nil {
		t.Fatal("a failed read stored the file")
	}
	if got, _ := fs.ReadFile(ram, "godeep/latest/Image.gz"); string(got) != "new" {
		t.Fatalf("a failed put changed the file to %q", got)
	}
	if _, err := fs.Stat(ram, "godeep/latest/Image.gz.part"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a failed put left the .part file: %v", err)
	}
	for _, bad := range []string{"ram:/", "ram:/godeep/", "nosuch:/x"} {
		if err := putFile(ctx, ns, bad, strings.NewReader("x")); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("link went down") }

func TestGoOutsideFallbackOnAddrInUse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Ensure 127.0.0.1:5640 is occupied on this host (if not already held by a running daemon).
	occ, err := (hostnet.Net{}).ListenPacket(ctx, "udp", "127.0.0.1:5640")
	if err == nil {
		defer occ.Close()
	} else if !errors.Is(err, cap.ErrAddrInUse) {
		t.Fatalf("occupy 127.0.0.1:5640: %v", err)
	}

	t.Run("fallback_enabled", func(t *testing.T) {
		pctx, pcancel := context.WithCancel(ctx)
		defer pcancel()

		tab := proc.NewTable()
		log := klog.New(nil, 0)
		env := sh.Env{Table: tab, Net: hostnet.Net{}, Log: log}
		p := startGoOutside(pctx, tab, nil, env, "127.0.0.1:5640", true, nil, &input.Broadcaster{}, nil, "")

		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(string(log.Bytes()), "gooutside: listening on udp 127.0.0.1:") {
			if time.Now().After(deadline) {
				t.Fatalf("gooutside did not fall back to ephemeral port; log:\n%s", log.Bytes())
			}
			select {
			case <-p.Done():
				t.Fatalf("gooutside exited early: %v; log:\n%s", p.Err(), log.Bytes())
			default:
			}
			time.Sleep(10 * time.Millisecond)
		}
		s := string(log.Bytes())
		if strings.Contains(s, "gooutside: listening on udp 127.0.0.1:5640 ") {
			t.Fatalf("gooutside bound 127.0.0.1:5640 while it was occupied:\n%s", s)
		}

		pcancel()
		_ = p.Wait(ctx)
	})

	t.Run("fallback_disabled", func(t *testing.T) {
		pctx, pcancel := context.WithCancel(ctx)
		defer pcancel()

		tab := proc.NewTable()
		log := klog.New(nil, 0)
		env := sh.Env{Table: tab, Net: hostnet.Net{}, Log: log}
		p := startGoOutside(pctx, tab, nil, env, "127.0.0.1:5640", false, nil, &input.Broadcaster{}, nil, "")
		err := p.Wait(ctx)
		if !errors.Is(err, cap.ErrAddrInUse) {
			t.Fatalf("gooutside exit err = %v, want cap.ErrAddrInUse; log:\n%s", err, log.Bytes())
		}
	})
}
