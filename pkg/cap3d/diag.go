package cap3d

import (
	"fmt"
	"image"
	"strings"
	"time"
)

// RenderStats holds exact per-sub-phase timings and primitive counts for one
// CPU RenderFrame call.
type RenderStats struct {
	ClearZMs      float64
	WireframeMs   float64
	TorusMs       float64
	NodesMs       float64
	HUDMs         float64
	TotalMs       float64
	TrisSubmitted int
	TrisDrawn     int
	LinesDrawn    int
	PixelsWritten int
}

// FrameDiag captures live per-frame bottlenecks and visual quality diagnostics
// explaining why the demo is slow or looks pixelated / flat-shaded.
type FrameDiag struct {
	ShowBar           bool // compact 2-line diagnostic strip above footer
	Verbose           bool // expanded breakdown card (toggled via [I])
	DisplayName       string
	RenderW, RenderH  int
	PanelW, PanelH    int
	NotchRect         image.Rectangle
	NotchClipHUD      bool
	PixBacking        string
	PixReadMBps       float64
	HeapReadMBps      float64
	AGXClearMs        float64
	CPURasterMs       float64
	BlitScaleMs       float64
	PresentMs         float64
	FrameTotalMs      float64
	LastRender        RenderStats
	DMALeakKBPerFrame float64
	DMATotalMB        float64
	VMObjs            int
}

// ScaleFactors returns horizontal and vertical upscale multipliers from render
// buffer to display panel.
func (d FrameDiag) ScaleFactors() (sx, sy float64) {
	if d.RenderW > 0 {
		sx = float64(d.PanelW) / float64(d.RenderW)
	}
	if d.RenderH > 0 {
		sy = float64(d.PanelH) / float64(d.RenderH)
	}
	return sx, sy
}

// BlitByteReads returns the number of source bytes BlitToSurface reads per
// frame (exact 1× or 2× reads each source pixel once; general scale reads once
// per unique source row).
func (d FrameDiag) BlitByteReads() int64 {
	if d.PanelW == d.RenderW && d.PanelH == d.RenderH {
		return int64(d.RenderW) * int64(d.RenderH) * 4
	}
	if d.PanelW == d.RenderW*2 && d.PanelH == d.RenderH*2 {
		return int64(d.RenderW) * int64(d.RenderH) * 4
	}
	return int64(d.PanelW) * int64(d.RenderH) * 4
}

// DominantBottleneck returns the name and share (%) of the slowest frame phase.
func (d FrameDiag) DominantBottleneck() (name string, ms, pct float64) {
	total := d.FrameTotalMs
	if total <= 0 {
		total = d.AGXClearMs + d.CPURasterMs + d.BlitScaleMs + d.PresentMs
	}
	bestName, bestMs := "CPU-3D", d.CPURasterMs
	if d.BlitScaleMs > bestMs {
		bestName, bestMs = "BlitScale", d.BlitScaleMs
	}
	if d.PresentMs > bestMs {
		bestName, bestMs = "Present", d.PresentMs
	}
	if d.AGXClearMs > bestMs {
		bestName, bestMs = "AGX-GPU", d.AGXClearMs
	}
	if total > 0 {
		pct = bestMs / total * 100.0
	}
	return bestName, bestMs, pct
}

// diagReadSink prevents the compiler from dead-code-eliminating MeasureByteReadMBps.
var diagReadSink uint64

// MeasureByteReadMBps measures actual sequential byte-read bandwidth (MB/s) on
// buf using the same 3-of-4-byte BGRA access pattern as BlitToSurface. On
// Apple M1 Pro, Normal Non-Cacheable DMA buffers measure orders of magnitude
// slower than cached Go heap RAM. It stops after the first pass that ends 10 ms
// or more from the start, so startup never stalls.
func MeasureByteReadMBps(buf []byte) float64 {
	n := len(buf)
	if n < 4096 {
		return 0
	}
	if n > 256*1024 {
		n = 256 * 1024
	}
	n &^= 3
	// Many clock steps long: Windows' clock moves in steps of 0.5 ms or more,
	// and one pass over cached RAM is shorter than that.
	const minDur = 10 * time.Millisecond
	var sum uint64
	var bytesRead int64
	var el time.Duration
	for t0 := time.Now(); el < minDur; el = time.Since(t0) {
		for i := 0; i < n; i += 4 {
			sum += uint64(buf[i]) + uint64(buf[i+1]) + uint64(buf[i+2])
		}
		bytesRead += int64(n/4) * 3
	}
	diagReadSink ^= sum
	return float64(bytesRead) / (1024 * 1024) / el.Seconds()
}

// FormatDiagReport builds a multi-line forensic summary explaining frame
// timing, memory bandwidth hazards, visual quality causes, and DMA growth.
func FormatDiagReport(d FrameDiag, frames int, elapsed time.Duration, avgAGX, avgCPU, avgBlit, avgPresent float64) string {
	var b strings.Builder
	avgTotal := avgAGX + avgCPU + avgBlit + avgPresent
	fps := 0.0
	if elapsed > 0 {
		fps = float64(frames) / elapsed.Seconds()
	}
	pct := func(v float64) float64 {
		if avgTotal <= 0 {
			return 0
		}
		return v / avgTotal * 100
	}
	sx, sy := d.ScaleFactors()

	fmt.Fprintf(&b, "=== AGX Demo Diagnostics (%s, %d frames in %v, %.2f FPS) ===\n",
		d.DisplayName, frames, elapsed.Round(time.Millisecond), fps)
	fmt.Fprintf(&b, "1. Frame Time Breakdown (avg %.2f ms/frame):\n", avgTotal)
	fmt.Fprintf(&b, "   - AGX GPU compute (live wave strip): %7.2f ms (%5.1f%%)  [ShaderSeq32 strip; Stage 5 3D tiler next]\n", avgAGX, pct(avgAGX))
	fmt.Fprintf(&b, "   - CPU 3D Phong+AA raster + HUD:      %7.2f ms (%5.1f%%)  [bg+z %.1f + wireAA %.1f + torus %.1f + nodes %.1f + hud %.1f ms; %d/%d tris, %d lines, %d px]\n",
		avgCPU, pct(avgCPU),
		d.LastRender.ClearZMs, d.LastRender.WireframeMs, d.LastRender.TorusMs, d.LastRender.NodesMs, d.LastRender.HUDMs,
		d.LastRender.TrisDrawn, d.LastRender.TrisSubmitted, d.LastRender.LinesDrawn, d.LastRender.PixelsWritten)
	fmt.Fprintf(&b, "   - CPU BlitToSurface upscale:         %7.2f ms (%5.1f%%)  [%dx%d -> %dx%d (%.2fx), %.2f MB src read/frame]\n",
		avgBlit, pct(avgBlit), d.RenderW, d.RenderH, d.PanelW, d.PanelH, (sx+sy)*0.5, float64(d.BlitByteReads())/(1024*1024))
	fmt.Fprintf(&b, "   - Display Present / Scanout Swap:    %7.2f ms (%5.1f%%)  [%.1f MB panel surface upload]\n",
		avgPresent, pct(avgPresent), float64(d.PanelW*d.PanelH*4)/(1024*1024))

	fmt.Fprintf(&b, "2. Memory Cacheability Probe:\n")
	fmt.Fprintf(&b, "   - Render buffer backing: %s\n", d.PixBacking)
	if d.PixReadMBps > 0 && d.HeapReadMBps > 0 {
		ratio := d.HeapReadMBps / d.PixReadMBps
		fmt.Fprintf(&b, "   - Sequential read speed: pix=%.1f MB/s vs cached Go RAM=%.1f MB/s (%.1fx ratio)\n",
			d.PixReadMBps, d.HeapReadMBps, ratio)
		if ratio > 4.0 {
			fmt.Fprintf(&b, "   - HAZARD: render buffer is reading uncached NormalNC DMA memory!\n")
		}
	}

	fmt.Fprintf(&b, "3. Visual Quality & Pipeline:\n")
	fmt.Fprintf(&b, "   - Resolution scaling: %dx%d -> %dx%d (%.2fx x %.2fx)\n",
		d.RenderW, d.RenderH, d.PanelW, d.PanelH, sx, sy)
	fmt.Fprintf(&b, "   - Shading & AA: per-pixel Phong + Fresnel iridescence, Xiaolin Wu AA lines, additive glow particles, radial backdrop\n")
	if !d.NotchRect.Empty() {
		fmt.Fprintf(&b, "   - Notch status: panel notch %v, HUD clipped: %v\n", d.NotchRect, d.NotchClipHUD)
	}

	if d.DMATotalMB > 0 || d.DMALeakKBPerFrame > 0 {
		fmt.Fprintf(&b, "4. AGX DMA Memory Growth:\n")
		fmt.Fprintf(&b, "   - Live AGX DMA: %.2f MiB (%d user-VM objs), growth +%.1f KiB/frame\n",
			d.DMATotalMB, d.VMObjs, d.DMALeakKBPerFrame)
	}
	return b.String()
}
