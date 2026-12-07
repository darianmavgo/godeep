//go:build gooutside

// Package gooutside_live verifies live GoOutside connectivity over a real
// network (e.g. Tailscale or USB-C) against a running godeep instance.
//
// Usage:
//
//	GOOUTSIDE_TARGET=100.118.30.16:5640 go test -v -tags gooutside ./tests/gooutside/
package gooutside_live

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"godeep/pkg/gooutside"
)

func liveAddr(t *testing.T) string {
	t.Helper()
	addr := strings.TrimSpace(os.Getenv("GOOUTSIDE_TARGET"))
	if addr == "" {
		addr = strings.TrimSpace(os.Getenv("TARGET"))
	}
	if addr == "" {
		t.Fatal("set GOOUTSIDE_TARGET (or TARGET), e.g. GOOUTSIDE_TARGET=100.118.30.16:5640")
	}
	if !strings.Contains(addr, ":") {
		addr = fmt.Sprintf("%s:%d", addr, gooutside.DefaultPort)
	}
	return addr
}

func dialLive(t *testing.T) (*gooutside.Client, func()) {
	t.Helper()
	addr := liveAddr(t)
	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := gooutside.Dial(ctx, pc, addr)
	if err != nil {
		pc.Close()
		t.Fatalf("gooutside dial %s: %v", addr, err)
	}
	return cl, func() {
		cl.Close()
		pc.Close()
	}
}

func TestLiveExec(t *testing.T) {
	cl, cleanup := dialLive(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := cl.Exec(ctx, "echo gooutside-ok")
	if err != nil {
		t.Fatalf("exec echo: %v", err)
	}
	if !strings.Contains(string(out), "gooutside-ok") {
		t.Fatalf("unexpected echo output: %q", string(out))
	}

	up, err := cl.Exec(ctx, "uptime")
	if err != nil {
		t.Fatalf("exec uptime: %v", err)
	}
	t.Logf("remote uptime: %s", strings.TrimSpace(string(up)))
}

func TestLiveLogs(t *testing.T) {
	cl, cleanup := dialLive(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	logs, err := cl.Logs(ctx)
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if len(logs) == 0 {
		t.Fatal("expected non-empty remote kernel logs")
	}
	t.Logf("fetched %d bytes of remote kernel logs", len(logs))
}

func TestLivePutAndReadBack(t *testing.T) {
	cl, cleanup := dialLive(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	payload := fmt.Sprintf("gooutside-probe-%d\n", time.Now().UnixNano())
	const remotePath = "ram:/gooutside-live-probe.txt"
	if err := cl.Put(ctx, remotePath, bytes.NewBufferString(payload), int64(len(payload))); err != nil {
		t.Fatalf("put %s: %v", remotePath, err)
	}
	got, err := cl.Exec(ctx, "cat "+remotePath)
	if err != nil {
		t.Fatalf("read back %s: %v", remotePath, err)
	}
	if string(got) != payload {
		t.Fatalf("round-trip mismatch: got %q, want %q", string(got), payload)
	}
}
