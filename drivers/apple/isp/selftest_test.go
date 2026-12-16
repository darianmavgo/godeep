package isp

import "testing"

func TestLuma(t *testing.T) {
	// 2x2 picture, stride 4: the padding (9) is not part of it.
	f := Frame{Width: 2, Height: 2, StrideY: 4, StrideUV: 4, NV12: []byte{10, 20, 9, 9, 20, 10, 9, 9, 128, 128, 9, 9}}
	if m, d := luma(f); m != 15 || d != 5 {
		t.Fatalf("mean %v, deviation %v; want 15, 5", m, d)
	}
	if m, d := luma(Frame{Width: 4, Height: 4, StrideY: 4}); m != 0 || d != 0 {
		t.Fatalf("empty frame: %v, %v", m, d)
	}
}
