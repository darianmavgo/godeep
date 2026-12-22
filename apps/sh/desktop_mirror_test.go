package sh

import (
	"bytes"
	"context"
	"testing"

	"godeep/kernel/ipc"
)

func TestOpenDesktopMirrorPort(t *testing.T) {
	ns := ipc.NewNamespace()
	if _, _, ok := OpenDesktopMirror(context.Background(), ns, "ssh · test", nil); ok {
		t.Fatal("expected ok=false when no desktop is publishing")
	}

	port := ipc.NewPort[MirrorRequest, MirrorResponse](DesktopMirrorPort)
	unpub, err := ns.Publish(port)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	defer unpub()

	var buf bytes.Buffer
	closed := false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = port.Serve(ctx, func(_ context.Context, req MirrorRequest) (MirrorResponse, error) {
			if req.Title != "ssh · root@192.168.4.37" {
				t.Errorf("unexpected title %q", req.Title)
			}
			return MirrorResponse{
				Out:   &safeMirrorWriter{w: &buf},
				Close: func() { closed = true },
			}, nil
		})
	}()

	w, closeFn, ok := OpenDesktopMirror(ctx, ns, "ssh · root@192.168.4.37", make(chan byte, 8))
	if !ok {
		t.Fatal("expected ok=true when desktop.mirror is published")
	}
	if _, err := w.Write([]byte("hello from ssh\r\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	closeFn()
	if buf.String() != "hello from ssh\r\n" {
		t.Fatalf("mirrored output = %q", buf.String())
	}
	if !closed {
		t.Fatal("expected closeFn to run")
	}
}
