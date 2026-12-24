package hostipc

import (
	"os"
	"testing"
)

func TestViewportSurfaceDoubleBuffer(t *testing.T) {
	dir := t.TempDir()
	surf, err := NewViewportSurface("gomium-main", dir)
	if err != nil {
		t.Fatalf("NewViewportSurface: %v", err)
	}

	rgba := make([]byte, 4*2*4) // 4x2 RGBA8
	rgba[0] = 0xAA

	n1, err := surf.WriteFrame(rgba, 4, 2, 2.0, DirtyRect{})
	if err != nil {
		t.Fatalf("WriteFrame 1: %v", err)
	}
	if n1.Seq != 1 || n1.Width != 4 || n1.Height != 2 || n1.Scale != 2.0 {
		t.Fatalf("unexpected notice 1: %+v", n1)
	}
	if n1.DirtyRect.Width != 4 || n1.DirtyRect.Height != 2 {
		t.Fatalf("expected full dirty rect, got %+v", n1.DirtyRect)
	}

	n2, err := surf.WriteFrame(rgba, 4, 2, 2.0, DirtyRect{X: 1, Y: 0, Width: 2, Height: 1})
	if err != nil {
		t.Fatalf("WriteFrame 2: %v", err)
	}
	if n2.Seq != 2 || n2.Path == n1.Path {
		t.Fatalf("expected alternating double-buffer paths, got %q and %q", n1.Path, n2.Path)
	}

	raw, err := os.ReadFile(n2.Path)
	if err != nil || len(raw) != len(rgba) || raw[0] != 0xAA {
		t.Fatalf("read back surface file: err=%v len=%d", err, len(raw))
	}

	enc, err := n2.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	dec, err := DecodeFrameNotice(enc)
	if err != nil || dec.Seq != n2.Seq || dec.Path != n2.Path {
		t.Fatalf("DecodeFrameNotice: err=%v dec=%+v", err, dec)
	}
}
