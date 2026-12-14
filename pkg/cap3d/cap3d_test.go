package cap3d

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"godeep/kernel/font"
)

func TestLoadEmbeddedAndRender(t *testing.T) {
	m, err := LoadEmbedded(context.Background())
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	if len(m.Nodes) < 40 {
		t.Fatalf("expected >=40 capability nodes from SQLite, got %d", len(m.Nodes))
	}
	if len(m.Edges) < 20 {
		t.Fatalf("expected >=20 edges from SQLite, got %d", len(m.Edges))
	}
	if m.FrontierZ <= 0 {
		t.Fatalf("expected positive Z verified frontier, got %v", m.FrontierZ)
	}

	const w, h = 480, 300
	pix := make([]byte, w*h*4)
	r := NewRenderer(w, h)
	face, err := font.UI(14)
	if err != nil {
		t.Fatalf("font.UI: %v", err)
	}
	stats := r.RenderFrameWithStats(pix, w*4, m, DefaultCamera(), 1.25, HUD{
		Backend:   "Apple M1 Pro AGX G13S",
		Preset:    "ISO",
		FPS:       0.7,
		AGXStamp:  0x500,
		AGXActive: true,
		ShowTorus: true,
		AutoOrbit: true,
		NodeCount: len(m.Nodes),
		EdgeCount: len(m.Edges),
		Diag: FrameDiag{
			ShowBar:           true,
			Verbose:           true,
			DisplayName:       "dcp0",
			RenderW:           1024,
			RenderH:           640,
			PanelW:            3456,
			PanelH:            2234,
			NotchRect:         image.Rect(1528, 0, 1928, 74),
			NotchClipHUD:      true,
			PixBacking:        "AGX-DMA (NormalNC uncached on M1)",
			PixReadMBps:       42,
			HeapReadMBps:      16000,
			AGXClearMs:        2.7,
			CPURasterMs:       85,
			BlitScaleMs:       1280,
			PresentMs:         42,
			FrameTotalMs:      1410,
			DMALeakKBPerFrame: 224,
			DMATotalMB:        19.2,
			VMObjs:            175,
		},
	}, face, true)

	if stats.TrisSubmitted == 0 || stats.TrisDrawn == 0 || stats.LinesDrawn == 0 || stats.PixelsWritten == 0 {
		t.Fatalf("expected non-zero render stats, got %+v", stats)
	}

	nonBg := 0
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 0x1b || pix[i+1] != 0x12 || pix[i+2] != 0x0f {
			nonBg++
		}
	}
	if nonBg < 1000 {
		t.Fatalf("expected rendered 3D scene pixels, got only %d non-background pixels", nonBg)
	}
}

func TestFrameDiagReportAndBandwidth(t *testing.T) {
	buf := make([]byte, 64*1024)
	mbps := MeasureByteReadMBps(buf)
	if mbps <= 0 {
		t.Fatalf("expected positive byte-read bandwidth, got %v", mbps)
	}

	d := FrameDiag{
		DisplayName:       "dcp0",
		RenderW:           1024,
		RenderH:           640,
		PanelW:            3456,
		PanelH:            2234,
		NotchRect:         image.Rect(1528, 0, 1928, 74),
		NotchClipHUD:      true,
		PixBacking:        "AGX-DMA (NormalNC uncached on M1)",
		PixReadMBps:       42.0,
		HeapReadMBps:      16000.0,
		AGXClearMs:        2.7,
		CPURasterMs:       85.0,
		BlitScaleMs:       1280.0,
		PresentMs:         42.0,
		FrameTotalMs:      1409.7,
		DMALeakKBPerFrame: 224.0,
		DMATotalMB:        19.2,
		VMObjs:            175,
	}
	name, _, pct := d.DominantBottleneck()
	if name != "BlitScale" || pct < 85 {
		t.Fatalf("expected BlitScale >85%% bottleneck, got %s (%.1f%%)", name, pct)
	}
	if reads := d.BlitByteReads(); reads != 3456*640*4 {
		t.Fatalf("unexpected blit byte reads: %d", reads)
	}
	d2 := d
	d2.RenderW, d2.RenderH = 1728, 1117
	if reads := d2.BlitByteReads(); reads != 1728*1117*4 {
		t.Fatalf("unexpected 2x retina blit byte reads: %d", reads)
	}
	rep := FormatDiagReport(d, 10, 14*time.Second, 2.7, 85.0, 1280.0, 42.0)
	for _, want := range []string{"Frame Time Breakdown", "HAZARD", "per-pixel Phong", "Notch status", "AGX DMA Memory Growth"} {
		if !strings.Contains(rep, want) {
			t.Fatalf("diagnostic report missing %q:\n%s", want, rep)
		}
	}
}

func BenchmarkRender1728x1117(b *testing.B) {
	m, err := LoadEmbedded(context.Background())
	if err != nil {
		b.Fatal(err)
	}
	const w, h = 1728, 1117
	pix := make([]byte, w*h*4)
	r := NewRenderer(w, h)
	face, err := font.UI(17)
	if err != nil {
		b.Fatal(err)
	}
	cam := DefaultCamera()
	hud := HUD{
		Backend:      "CPU (8 cores)",
		Preset:       "ISO",
		FPS:          60.0,
		AGXStamp:     0x500,
		AGXElapsed:   1.2,
		AGXActive:    true,
		TopInset:     39,
		ShowTorus:    true,
		AutoOrbit:    true,
		NodeCount:    len(m.Nodes),
		EdgeCount:    len(m.Edges),
		Diag: FrameDiag{
			ShowBar:     true,
			DisplayName: "dcp0",
			RenderW:     w,
			RenderH:     h,
			PanelW:      3456,
			PanelH:      2234,
			PixBacking:  "Go heap (cached write-back RAM)",
		},
	}
	b.ResetTimer()
	var last RenderStats
	for i := 0; i < b.N; i++ {
		last = r.RenderFrameWithStats(pix, w*4, m, cam, 1.25+float64(i)*0.05, hud, face, true)
	}
	b.ReportMetric(last.TotalMs, "total_ms")
	b.ReportMetric(last.ClearZMs, "clearz_ms")
	b.ReportMetric(last.WireframeMs, "wire_ms")
	b.ReportMetric(last.TorusMs, "torus_ms")
	b.ReportMetric(last.NodesMs, "nodes_ms")
	b.ReportMetric(last.HUDMs, "hud_ms")
}

func BenchmarkBlit1728to3456(b *testing.B) {
	const rw, rh = 1728, 1117
	src := make([]byte, rw*rh*4)
	dst := make([]byte, (rw*2)*(rh*2)*4)
	b.SetBytes(int64(len(dst)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParallelBlit2x(dst, rw*2*4, src, rw, rh, rw*4)
	}
}

func BenchmarkCopy1728x1117(b *testing.B) {
	const rw, rh = 1728, 1117
	src := make([]byte, rw*rh*4)
	dst := make([]byte, rw*rh*4)
	b.SetBytes(int64(len(dst)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParallelCopyRect(dst, rw*4, src, rw*4, rw*4, rh)
	}
}
