package compositor

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"godeep/kernel/dma"
	"godeep/pkg/ca"
)

type fakeBackend struct {
	caps      BackendCaps
	lastFrame Frame
	submits   int
	vsync     chan time.Time
}

func (f *fakeBackend) Caps() BackendCaps     { return f.caps }
func (f *fakeBackend) Vsync() <-chan time.Time { return f.vsync }
func (f *fakeBackend) Submit(_ context.Context, frame Frame) error {
	f.lastFrame = frame
	f.submits++
	return nil
}

func TestHybridPromotionAndSoftwareFallback(t *testing.T) {
	mem := make([]byte, 2*1024*1024)
	pool := dma.New(dma.Region{Base: 0x1000000, Mem: mem})

	// Allocate two promotable DMA layers (workspace + cursor).
	wsBuf, err := pool.AllocPixelBuffer(64, 64, dma.FormatXRGB8888)
	if err != nil {
		t.Fatal(err)
	}
	defer wsBuf.Free()
	wsBuf.Fill(color.RGBA{R: 0x20, G: 0x40, B: 0x80, A: 0xff})

	curBuf, err := pool.AllocPixelBuffer(16, 16, dma.FormatARGB8888)
	if err != nil {
		t.Fatal(err)
	}
	defer curBuf.Free()
	curBuf.Fill(color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})

	root := ca.NewLayer("bg", image.Rect(0, 0, 128, 128))
	root.Color = color.RGBA{R: 0x10, G: 0x10, B: 0x10, A: 0xff}

	ws := ca.NewLayer("workspace", image.Rect(0, 0, 64, 64))
	ws.Promotable = true
	ws.Backing = wsBuf
	ws.ZIndex = 1

	cur := ca.NewLayer("cursor", image.Rect(0, 0, 16, 16))
	cur.Promotable = true
	cur.Backing = curBuf
	cur.PosX, cur.PosY = 20, 20
	cur.ZIndex = 10

	tree := ca.NewTree(root)
	tree.Commit(func(r *ca.Layer) {
		r.AddSublayer(ws)
		r.AddSublayer(cur)
	})
	snap, _ := tree.Snapshot(time.Now())

	// 1. Apple DCP-like backend (3 hardware planes): bg flattened to plane 0,
	//    workspace + cursor promoted to planes 1 and 2 (zero-copy).
	dcp := &fakeBackend{
		caps: BackendCaps{
			Size:          image.Pt(128, 128),
			MaxPlanes:     3,
			SupportsAlpha: true,
			NativeFormat:  dma.FormatXRGB8888,
		},
		vsync: make(chan time.Time, 1),
	}
	comp := New(dcp, pool)
	defer comp.Close()

	stats, err := comp.Compose(context.Background(), snap)
	if err != nil {
		t.Fatalf("Compose DCP: %v", err)
	}
	if stats.PromotedPlanes != 2 || stats.SoftwareLayers != 1 || stats.TotalPlanes != 3 {
		t.Fatalf("DCP stats = %+v, want Promoted=2 Software=1 Total=3", stats)
	}
	if dcp.lastFrame.Planes[0].Buffer == nil {
		t.Error("expected DMA-backed software fallback plane 0")
	}

	// 2. Single-plane backend (1 plane): everything flattens into 1 plane.
	single := &fakeBackend{
		caps: BackendCaps{
			Size:         image.Pt(128, 128),
			MaxPlanes:    1,
			NativeFormat: dma.FormatXRGB8888,
		},
		vsync: make(chan time.Time, 1),
	}
	compS := New(single, nil)
	statsS, err := compS.Compose(context.Background(), snap)
	if err != nil {
		t.Fatalf("Compose single-plane: %v", err)
	}
	if statsS.PromotedPlanes != 0 || statsS.SoftwareLayers != 3 || statsS.TotalPlanes != 1 {
		t.Fatalf("single-plane stats = %+v, want Promoted=0 Software=3 Total=1", statsS)
	}
}
