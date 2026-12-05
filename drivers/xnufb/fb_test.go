package xnufb

import "testing"

func TestDecodePack(t *testing.T) {
	// depth 30, rotate 1, boot rotate 2 → 3, scale 2 (stored as 1).
	packed := Pack(30, 1, 2, 2)
	enc, err := Decode(packed)
	if err != nil {
		t.Fatal(err)
	}
	if enc.Depth != 30 || enc.Rotate != 3 || enc.Scale != 2 {
		t.Fatalf("got %+v", enc)
	}
	if _, err := Decode(24); err == nil {
		t.Fatal("depth 24 accepted")
	}
	// A zero scale byte is scale 1, matching a bootloader that left it blank.
	enc, err = Decode(Pack(32, 0, 0, 1))
	if err != nil || enc.Scale != 1 || enc.Depth != 32 || enc.Rotate != 0 {
		t.Fatalf("identity %+v %v", enc, err)
	}
}

func TestPixelWords(t *testing.T) {
	cases := []struct {
		depth   int
		r, g, b uint8
		want    uint32
	}{
		{32, 0xff, 0, 0, 0x00ff0000},
		{32, 0, 0xff, 0, 0x0000ff00},
		{32, 0, 0, 0xff, 0x000000ff},
		{30, 0xff, 0, 0, 0xff << 22},
		{30, 0, 0xff, 0, 0xff << 12},
		{30, 0, 0, 0xff, 0xff << 2},
		{16, 0xff, 0, 0, 0x7c00},
		{16, 0, 0xff, 0, 0x03e0},
		{16, 0, 0, 0xff, 0x001f},
		{8, 0xff, 0, 0, 0x7 << 5},
	}
	for _, c := range cases {
		e := Encoding{Depth: c.depth, Scale: 1}
		got := e.RGB(c.r, c.g, c.b)
		if got != c.want {
			t.Errorf("depth %d rgb(%#x,%#x,%#x) = %#x, want %#x", c.depth, c.r, c.g, c.b, got, c.want)
		}
		// 30-bit keeps the low two bits of each channel clear.
		if c.depth == 30 && got&0x00300c03 != 0 {
			t.Errorf("depth 30 %#x has low channel bits set", got)
		}
	}
}

func TestFill30(t *testing.T) {
	const w, h, stride = 4, 3, 4*4 + 8
	pix := make([]byte, stride*h)
	f, err := Open(pix, Video{
		Base: 0xbe000000, RowBytes: stride, Width: w, Height: h,
		Depth: Pack(30, 0, 0, 1),
	})
	if err != nil {
		t.Fatal(err)
	}
	red := f.Enc.RGB(0xff, 0, 0)
	f.Fill(1, 1, 3, 2, red)
	if got := f.At(1, 1); got != red {
		t.Fatalf("pixel %#x", got)
	}
	if f.At(0, 1) != 0 || f.At(1, 0) != 0 || f.At(3, 1) != 0 {
		t.Fatal("fill spilled")
	}
	// Little-endian bytes of R<<22.
	o := 1*stride + 1*4
	if pix[o] != 0 || pix[o+1] != 0 || pix[o+2] != 0xc0 || pix[o+3] != 0x3f {
		t.Fatalf("bytes %x", pix[o:o+4])
	}
	if pix[1*stride+w*4] != 0 {
		t.Fatal("row padding written")
	}
}

func TestOpenRejects(t *testing.T) {
	pix := make([]byte, 10*4*2)
	if _, err := Open(pix, Video{RowBytes: 40, Width: 10, Height: 3, Depth: Pack(32, 0, 0, 1)}); err == nil {
		t.Fatal("short buffer accepted")
	}
	if _, err := Open(pix, Video{RowBytes: 39, Width: 10, Height: 2, Depth: Pack(32, 0, 0, 1)}); err == nil {
		t.Fatal("short stride accepted")
	}
	if _, ok := DepthOf("r5g6b5"); ok {
		t.Fatal("r5g6b5 is not XNU's 16-bit")
	}
	if d, ok := DepthOf("x2r10g10b10"); !ok || d != 30 {
		t.Fatalf("10-bit %d %v", d, ok)
	}
}
