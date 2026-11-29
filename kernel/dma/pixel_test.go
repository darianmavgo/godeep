package dma

import (
	"image/color"
	"testing"
)

func TestAllocPixelBuffer(t *testing.T) {
	mem := make([]byte, 256*1024)
	a := New(Region{Base: 0x100000, Mem: mem})

	pb, err := a.AllocPixelBuffer(100, 50, FormatARGB8888)
	if err != nil {
		t.Fatalf("AllocPixelBuffer: %v", err)
	}
	defer pb.Free()

	if pb.Phys()%PageAlign != 0 {
		t.Errorf("Phys %#x not aligned to %d", pb.Phys(), PageAlign)
	}
	if pb.Stride%64 != 0 || pb.Stride < 100*4 {
		t.Errorf("unexpected stride %d", pb.Stride)
	}
	want := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0x78}
	pb.Set(10, 20, want)
	got := pb.At(10, 20).(color.RGBA)
	if got != want {
		t.Errorf("At(10,20) = %v, want %v", got, want)
	}

	// Test 10-bit XRGB2101010 round-trip.
	pb10, err := a.AllocPixelBuffer(16, 16, FormatXRGB2101010)
	if err != nil {
		t.Fatalf("AllocPixelBuffer 10-bit: %v", err)
	}
	defer pb10.Free()
	c10 := color.RGBA{R: 0x80, G: 0x40, B: 0xc0, A: 0xff}
	pb10.Fill(c10)
	if got10 := pb10.At(5, 5).(color.RGBA); got10 != c10 {
		t.Errorf("10-bit At(5,5) = %v, want %v", got10, c10)
	}
}
