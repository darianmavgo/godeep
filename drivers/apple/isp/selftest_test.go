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

// TestCommandArea: commands land in the IPC surface, past the boot
// arguments, with room for a full buffer list.
func TestCommandArea(t *testing.T) {
	ipc := make([]byte, ipcSize)
	c, err := commandArea(ipc, 0x1000000, 0x440)
	if err != nil || c.Bus != 0x1000000+0x440+0x180+0x40 {
		t.Fatalf("bus %#x, %v", c.Bus, err)
	}
	c.Bytes[0] = 1
	if ipc[0x600] != 1 {
		t.Fatal("not a view of the IPC surface")
	}
	if _, err := encodeSubmit(c.Bytes, make([]uint64, maxPoolBuffers), make([]submitFrame, maxPoolBuffers)); err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{-0x200, ipcSize - 0x400} {
		if _, err := commandArea(ipc, 0, at); err == nil {
			t.Fatalf("arguments at %#x accepted", at)
		}
	}
}
