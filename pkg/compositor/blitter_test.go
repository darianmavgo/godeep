package compositor

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

// recordingBlitter is a pure-software HWBlitter used to verify registration,
// dispatch, and CPU fallback semantics without standing in for hardware.
type recordingBlitter struct {
	acceptBlit   bool
	acceptBlend  bool
	acceptFilter bool

	blitCalls   int
	blendCalls  int
	filterCalls int
	fillByte    byte
}

func (r *recordingBlitter) BlitRect(dst []byte, dstride int, _ []byte, _ int, rect image.Rectangle) bool {
	r.blitCalls++
	if !r.acceptBlit {
		return false
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			off := y*dstride + 4*x
			dst[off+0] = r.fillByte
			dst[off+1] = r.fillByte
			dst[off+2] = r.fillByte
			dst[off+3] = 0xff
		}
	}
	return true
}

func (r *recordingBlitter) BlendRect(dst []byte, dstride int, _ []byte, _ int, dstRect image.Rectangle, _ image.Point, _ float64) bool {
	r.blendCalls++
	if !r.acceptBlend {
		return false
	}
	for y := dstRect.Min.Y; y < dstRect.Max.Y; y++ {
		for x := dstRect.Min.X; x < dstRect.Max.X; x++ {
			off := y*dstride + 4*x
			dst[off+0] = r.fillByte
			dst[off+1] = r.fillByte
			dst[off+2] = r.fillByte
			dst[off+3] = 0xff
		}
	}
	return true
}

func (r *recordingBlitter) ApplyFilter(_ Filter, dst []byte, dstride int, _ []byte, _ int, out image.Rectangle, _ image.Point) bool {
	r.filterCalls++
	if !r.acceptFilter {
		return false
	}
	for y := out.Min.Y; y < out.Max.Y; y++ {
		for x := out.Min.X; x < out.Max.X; x++ {
			off := y*dstride + 4*x
			dst[off+0] = r.fillByte
			dst[off+1] = r.fillByte
			dst[off+2] = r.fillByte
			dst[off+3] = 0xff
		}
	}
	return true
}

func TestHWBlitterRegistrationAndDispatch(t *testing.T) {
	defer RegisterHWBlitter(nil)
	RegisterHWBlitter(nil)
	if CurrentHWBlitter() != nil {
		t.Fatal("expected nil HWBlitter initially")
	}

	rb := &recordingBlitter{
		acceptBlit:   true,
		acceptBlend:  true,
		acceptFilter: true,
		fillByte:     0x7a,
	}
	RegisterHWBlitter(rb)
	if CurrentHWBlitter() != rb {
		t.Fatal("CurrentHWBlitter did not return registered blitter")
	}

	// BlitRect should dispatch to HWBlitter.
	src := make([]byte, 4*4*4)
	dst := make([]byte, 4*4*4)
	BlitRect(dst, 16, src, 16, image.Rect(1, 1, 3, 3))
	if rb.blitCalls != 1 {
		t.Fatalf("blitCalls = %d, want 1", rb.blitCalls)
	}
	if dst[1*16+4*1] != 0x7a || dst[0] != 0 {
		t.Fatalf("BlitRect did not write via HWBlitter: dst[1,1]=%#x dst[0,0]=%#x", dst[1*16+4*1], dst[0])
	}

	// BlendRect should dispatch to HWBlitter.
	dstImg := image.NewRGBA(image.Rect(0, 0, 4, 4))
	srcImg := image.NewRGBA(image.Rect(0, 0, 4, 4))
	BlendRect(dstImg, image.Rect(0, 0, 2, 2), srcImg, image.Point{}, 0.5)
	if rb.blendCalls != 1 {
		t.Fatalf("blendCalls = %d, want 1", rb.blendCalls)
	}
	if dstImg.RGBAAt(0, 0).R != 0x7a {
		t.Fatalf("BlendRect did not write via HWBlitter: %+v", dstImg.RGBAAt(0, 0))
	}

	// Filter.Apply should dispatch to HWBlitter.
	dstF := make([]byte, 4*4*4)
	Filter{Warmth: 50}.Apply(dstF, 16, src, 16, image.Rect(0, 0, 4, 4), image.Pt(4, 4))
	if rb.filterCalls != 1 {
		t.Fatalf("filterCalls = %d, want 1", rb.filterCalls)
	}
	if dstF[0] != 0x7a {
		t.Fatalf("Filter.Apply did not write via HWBlitter: dstF[0]=%#x", dstF[0])
	}

	// Clearing registration restores nil.
	RegisterHWBlitter(nil)
	if CurrentHWBlitter() != nil {
		t.Fatal("expected nil HWBlitter after RegisterHWBlitter(nil)")
	}
}

func TestHWBlitterCPUFallback(t *testing.T) {
	defer RegisterHWBlitter(nil)

	// Reference CPU outputs with nil blitter.
	RegisterHWBlitter(nil)
	size := image.Pt(4, 4)
	stride := 4 * size.X
	src := make([]byte, stride*size.Y)
	for y := range size.Y {
		for x := range size.X {
			binary.LittleEndian.PutUint32(src[y*stride+4*x:], 0xffc08040)
		}
	}

	cpuBlit := make([]byte, len(src))
	BlitRect(cpuBlit, stride, src, stride, image.Rect(1, 1, 3, 3))

	cpuFilter := make([]byte, len(src))
	f := Filter{Warmth: 60, Dim: 25}
	f.Apply(cpuFilter, stride, src, stride, image.Rect(0, 0, 4, 4), size)

	cpuBlend := image.NewRGBA(image.Rect(0, 0, 4, 4))
	srcRGBA := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			cpuBlend.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 60, A: 255})
			srcRGBA.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	BlendRect(cpuBlend, image.Rect(0, 0, 4, 4), srcRGBA, image.Point{}, 0.5)

	// Register a blitter that declines every operation -> must match CPU identically.
	decliner := &recordingBlitter{}
	RegisterHWBlitter(decliner)

	fbBlit := make([]byte, len(src))
	BlitRect(fbBlit, stride, src, stride, image.Rect(1, 1, 3, 3))
	if decliner.blitCalls != 1 || !bytes.Equal(fbBlit, cpuBlit) {
		t.Fatalf("BlitRect fallback mismatch (calls=%d)", decliner.blitCalls)
	}

	fbFilter := make([]byte, len(src))
	f.Apply(fbFilter, stride, src, stride, image.Rect(0, 0, 4, 4), size)
	if decliner.filterCalls != 1 || !bytes.Equal(fbFilter, cpuFilter) {
		t.Fatalf("Filter.Apply fallback mismatch (calls=%d)", decliner.filterCalls)
	}

	fbBlend := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			fbBlend.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 60, A: 255})
		}
	}
	BlendRect(fbBlend, image.Rect(0, 0, 4, 4), srcRGBA, image.Point{}, 0.5)
	if decliner.blendCalls != 1 || !bytes.Equal(fbBlend.Pix, cpuBlend.Pix) {
		t.Fatalf("BlendRect fallback mismatch (calls=%d)", decliner.blendCalls)
	}
}
