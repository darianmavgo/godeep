package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"strconv"
	"strings"
	"time"

	"godeep/drivers/apple/agx"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/pkg/cap3d"
)

func init() {
	builtins["agx"] = builtin{"agx [status | test [N] | demo [SECONDS] | diag | log]: the Apple AGX GPU on the Mac (agx test runs compute shaders; agx demo renders the 3D capability graph with live diagnostics; agx diag benchmarks DMA vs cached RAM and render phases)", agxCmd}
}

// agxControl is what gpu0 offers (drivers/apple/agx *GPU).
type agxControl interface {
	Devices() []string
	Log() []string
	WaitReady(ctx context.Context) error
	SelfTest(ctx context.Context, count int) (string, error)
	NewFrameBuffer(ctx context.Context, w, h int) (*agx.FrameBuffer, error)
}

func findAGX(ctx context.Context, env Env) (agxControl, error) {
	if env.Dev == nil {
		return nil, errors.New("no devices")
	}
	gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	svc, err := env.Dev.Get(gctx, "gpu0")
	cancel()
	if err != nil {
		return nil, fmt.Errorf("gpu0: %w (enable agx first)", err)
	}
	g, ok := svc.(agxControl)
	if !ok {
		return nil, fmt.Errorf("gpu0 is a %T, not the AGX driver", svc)
	}
	return g, nil
}

func agxCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	if sub == "demo" {
		return agxDemo(ctx, env, p, args[1:])
	}
	if sub == "diag" {
		return agxDiag(ctx, env, p)
	}
	g, err := findAGX(ctx, env)
	if err != nil {
		return err
	}
	out := env.out()
	switch sub {
	case "", "status":
		fmt.Fprintln(out, strings.Join(g.Devices(), "\n"))
		return nil
	case "log":
		lines := g.Log()
		if len(lines) == 0 {
			fmt.Fprintln(out, "(no firmware log lines)")
			return nil
		}
		fmt.Fprintln(out, strings.Join(lines, "\n"))
		return nil
	case "test":
		count := 256
		if len(args) > 1 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n <= 0 {
				return fmt.Errorf("agx test: bad count %q", args[1])
			}
			count = n
		}
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		note, err := g.SelfTest(tctx, count)
		if err != nil {
			fmt.Fprintln(out, strings.Join(g.Devices(), "\n"))
			return err
		}
		fmt.Fprintln(out, note)
		return nil
	}
	return fmt.Errorf("agx: unknown %q (use status, test [N], demo [SECONDS], diag, or log)", sub)
}

// agxDemo displays the embedded SQLite 3D Capability Graph (from
// docs/capability3d/godeep_capability_3d.sqlite) + rotating Blinn-Phong
// Torus-Knot showcase directly on the display. When gpu0 (Apple AGX G13S) is
// present, every frame executes real ShaderFill32 + ShaderSeq32 compute
// shaders into a UAT-mapped GPU framebuffer; on targets without AGX it runs
// cleanly on CPU and labels the HUD accordingly.
func agxDemo(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	secs := 0.0
	if len(args) == 1 {
		v, err := strconv.ParseFloat(args[0], 64)
		if err != nil || v <= 0 {
			return fmt.Errorf("agx demo: bad SECONDS %q", args[0])
		}
		secs = v
	} else if len(args) > 1 {
		return errors.New("usage: agx demo [SECONDS]")
	}

	model, err := cap3d.LoadEmbedded(ctx)
	if err != nil {
		return err
	}
	disp, dispName, err := findDisplay(env)
	if err != nil {
		return fmt.Errorf("agx demo: %w", err)
	}

	sctx, release := context.WithCancel(ctx)
	defer release()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if secs > 0 {
		runCtx, cancel = context.WithTimeout(runCtx, time.Duration(secs*float64(time.Second)))
		defer cancel()
	}

	if env.TTY != nil {
		intr := env.TTY.Interrupts()
		p.Go(func(context.Context) {
			select {
			case <-intr:
				cancel()
			case <-runCtx.Done():
			}
		})
	}

	// Render at crisp 1024×640 (2.6 MiB DMA budget on Apple M1 Pro) or display
	// size if smaller, then scale cleanly onto the full display surface.
	sz := disp.Size()
	rw, rh := 1024, 640
	if sz.X < rw {
		rw = sz.X
	}
	if sz.Y < rh {
		rh = sz.Y
	}
	if rw < 320 {
		rw = sz.X
	}
	if rh < 200 {
		rh = sz.Y
	}

	surf, err := disp.NewSurface(sctx, sz.X, sz.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(runCtx, surf); err != nil {
		return err
	}

	face, _ := font.UI(15)
	renderer := cap3d.NewRenderer(rw, rh)

	var agxFB *agx.FrameBuffer
	backend := fmt.Sprintf("CPU fallback (%d cores, no AGX)", runtime.GOMAXPROCS(0))
	if g, err := findAGX(runCtx, env); err == nil {
		if fb, err := g.NewFrameBuffer(runCtx, rw, rh); err == nil {
			agxFB = fb
			defer agxFB.Close(context.WithoutCancel(ctx))
			backend = "Apple M1 Pro AGX G13S"
		}
	}

	var pix []byte
	stride := rw * 4
	pixBacking := "Go heap (cached RAM)"
	if agxFB != nil {
		pix = agxFB.Bytes()
		stride = agxFB.Stride()
		pixBacking = "AGX-DMA (NormalNC uncached on M1)"
	} else {
		pix = make([]byte, stride*rh)
	}

	// Probe real sequential byte-read bandwidth of pix vs cached Go heap RAM.
	cachedProbe := make([]byte, 256*1024)
	heapReadMBps := cap3d.MeasureByteReadMBps(cachedProbe)
	pixReadMBps := cap3d.MeasureByteReadMBps(pix)

	var notchRect image.Rectangle
	if n, ok := disp.(gpu.Notch); ok {
		notchRect = n.NotchRect()
	}
	syScale := float64(sz.Y) / float64(rh)
	notchClipHUD := !notchRect.Empty() && notchRect.Max.Y > int(6*syScale)

	// Optional non-blocking keyboard control when attached to a TTY.
	var keyCh <-chan byte
	if env.TTY != nil {
		if raw, rel, err := env.TTY.Raw(); err == nil {
			keyCh = raw
			defer rel()
		}
	}

	cam, preset := cap3d.PresetCamera(1)
	autoOrbit := true
	showTorus := true
	diagVerbose := false
	start := time.Now()
	frames := 0
	var lastStamp uint32
	var lastGPUMs float64
	var gpuPasses int
	var sumAGX, sumCPU, sumBlit, sumPresent float64

	diag := cap3d.FrameDiag{
		ShowBar:      true,
		Verbose:      diagVerbose,
		DisplayName:  dispName,
		RenderW:      rw,
		RenderH:      rh,
		PanelW:       sz.X,
		PanelH:       sz.Y,
		NotchRect:    notchRect,
		NotchClipHUD: notchClipHUD,
		PixBacking:   pixBacking,
		PixReadMBps:  pixReadMBps,
		HeapReadMBps: heapReadMBps,
	}
	var prevDMABytes int
	if agxFB != nil {
		vmB, vmO, kernB := agxFB.DiagStats()
		prevDMABytes = vmB + kernB
		diag.DMATotalMB = float64(prevDMABytes) / (1024 * 1024)
		diag.VMObjs = vmO
	}

	const bgBGRA uint32 = 0xff0f121b // little-endian BGRA for RGB(15, 18, 27)

	for runCtx.Err() == nil {
		// Drain pending keystrokes.
	drainKeys:
		for {
			select {
			case k := <-keyCh:
				switch k {
				case 'q', 'Q', 0x1b, 0x03:
					cancel()
					break drainKeys
				case ' ':
					autoOrbit = !autoOrbit
				case 'g', 'G':
					showTorus = !showTorus
				case 'i', 'I':
					diagVerbose = !diagVerbose
					diag.Verbose = diagVerbose
				case '1', '2', '3', '4', '5':
					cam, preset = cap3d.PresetCamera(int(k - '0'))
				case 'a', 'A':
					cam.YawDeg -= 8
				case 'd', 'D':
					cam.YawDeg += 8
				case 'w', 'W':
					if cam.PitchDeg < 82 {
						cam.PitchDeg += 6
					}
				case 's', 'S':
					if cam.PitchDeg > -82 {
						cam.PitchDeg -= 6
					}
				case '+', '=':
					if cam.Radius > 60 {
						cam.Radius -= 15
					}
				case '-', '_':
					if cam.Radius < 420 {
						cam.Radius += 15
					}
				}
			default:
				break drainKeys
			}
		}
		if runCtx.Err() != nil {
			break
		}

		tFrame := time.Now()
		tSec := time.Since(start).Seconds()
		if autoOrbit {
			cam.YawDeg = -128 + tSec*22.0
		}

		clearCPU := true
		agxMs := 0.0
		if agxFB != nil {
			waveSeed := 0xff104060 + uint32(frames*0x00030507)
			t0 := time.Now()
			st, err := agxFB.ClearAndStrip(runCtx, bgBGRA, waveSeed, 6)
			agxMs = float64(time.Since(t0).Microseconds()) / 1000.0
			if err == nil {
				clearCPU = false
				lastStamp = st.Stamp
				lastGPUMs = float64(st.Elapsed.Microseconds()) / 1000.0
				gpuPasses++
			}
			vmB, vmO, kernB := agxFB.DiagStats()
			curDMA := vmB + kernB
			if curDMA > prevDMABytes {
				diag.DMALeakKBPerFrame = float64(curDMA-prevDMABytes) / 1024.0
			}
			prevDMABytes = curDMA
			diag.DMATotalMB = float64(curDMA) / (1024 * 1024)
			diag.VMObjs = vmO
		}

		fps := 0.0
		if tSec > 0.05 {
			fps = float64(frames) / tSec
		}
		diag.AGXClearMs = agxMs
		hud := cap3d.HUD{
			Backend:    backend,
			Preset:     preset,
			FPS:        fps,
			AGXStamp:   lastStamp,
			AGXElapsed: lastGPUMs,
			AGXActive:  agxFB != nil && gpuPasses > 0,
			ShowTorus:  showTorus,
			AutoOrbit:  autoOrbit,
			NodeCount:  len(model.Nodes),
			EdgeCount:  len(model.Edges),
			Diag:       diag,
		}
		rstats := renderer.RenderFrameWithStats(pix, stride, model, cam, tSec, hud, face, clearCPU)
		cpuMs := rstats.TotalMs

		tBlit := time.Now()
		cap3d.BlitToSurface(surf, pix, rw, rh, stride)
		blitMs := float64(time.Since(tBlit).Microseconds()) / 1000.0

		tPres := time.Now()
		if err := surf.Present(runCtx, surf.Bounds()); err != nil {
			if runCtx.Err() != nil {
				break
			}
			return err
		}
		presentMs := float64(time.Since(tPres).Microseconds()) / 1000.0

		diag.CPURasterMs = cpuMs
		diag.BlitScaleMs = blitMs
		diag.PresentMs = presentMs
		diag.FrameTotalMs = float64(time.Since(tFrame).Microseconds()) / 1000.0
		diag.LastRender = rstats

		sumAGX += agxMs
		sumCPU += cpuMs
		sumBlit += blitMs
		sumPresent += presentMs
		frames++
	}

	el := time.Since(start)
	fps := 0.0
	if el > 0 {
		fps = float64(frames) / el.Seconds()
	}
	if gpuPasses > 0 {
		fmt.Fprintf(env.out(), "agx demo on %s (%s, %dx%d): %d frames in %v (%.1f fps, %d AGX compute passes, last stamp %#x, %.2f ms/pass)\n",
			dispName, backend, sz.X, sz.Y, frames, el.Round(time.Millisecond), fps, gpuPasses, lastStamp, lastGPUMs)
	} else {
		fmt.Fprintf(env.out(), "agx demo on %s (%s, %dx%d): %d frames in %v (%.1f fps)\n",
			dispName, backend, sz.X, sz.Y, frames, el.Round(time.Millisecond), fps)
	}
	if frames > 0 {
		n := float64(frames)
		fmt.Fprint(env.out(), cap3d.FormatDiagReport(diag, frames, el, sumAGX/n, sumCPU/n, sumBlit/n, sumPresent/n))
	}
	return nil
}

// agxDiag runs a fast non-interactive A/B benchmark of the agx demo pipeline
// comparing cached Go heap RAM against the AGX UAT DMA framebuffer (NormalNC
// on Apple M1 Pro), plus per-sub-phase CPU raster, BlitToSurface upscale,
// notch overlap, and per-submit DMA growth diagnostics.
func agxDiag(ctx context.Context, env Env, _ *proc.Proc) error {
	out := env.out()
	model, err := cap3d.LoadEmbedded(ctx)
	if err != nil {
		return err
	}
	disp, dispName, err := findDisplay(env)
	if err != nil {
		return fmt.Errorf("agx diag: %w", err)
	}
	sz := disp.Size()
	rw, rh := 1024, 640
	if sz.X < rw {
		rw = sz.X
	}
	if sz.Y < rh {
		rh = sz.Y
	}
	if rw < 320 {
		rw = sz.X
	}
	if rh < 200 {
		rh = sz.Y
	}

	var notchRect image.Rectangle
	if n, ok := disp.(gpu.Notch); ok {
		notchRect = n.NotchRect()
	}
	syScale := float64(sz.Y) / float64(rh)
	notchClipHUD := !notchRect.Empty() && notchRect.Max.Y > int(6*syScale)

	sctx, release := context.WithCancel(ctx)
	defer release()
	surf, err := disp.NewSurface(sctx, sz.X, sz.Y)
	if err != nil {
		return err
	}

	face, _ := font.UI(15)
	renderer := cap3d.NewRenderer(rw, rh)
	cam, preset := cap3d.PresetCamera(1)
	stride := rw * 4
	cachedPix := make([]byte, stride*rh)

	fmt.Fprintf(out, "=== AGX Demo A/B Pipeline Diagnostics ===\n")
	fmt.Fprintf(out, "Display: %s  panel=%dx%d  render=%dx%d (scale %.2fx x %.2fx nearest)  GOMAXPROCS=%d\n",
		dispName, sz.X, sz.Y, rw, rh, float64(sz.X)/float64(rw), syScale, runtime.GOMAXPROCS(0))
	if !notchRect.Empty() {
		fmt.Fprintf(out, "Notch:   %v  overlaps top HUD (y=6..60 -> scaled y=%d..%d): %v\n",
			notchRect, int(6*syScale), int(60*syScale), notchClipHUD)
	}

	heapMBps := cap3d.MeasureByteReadMBps(cachedPix)
	hud := cap3d.HUD{
		Backend:   "cached Go heap",
		Preset:    preset,
		ShowTorus: true,
		NodeCount: len(model.Nodes),
		EdgeCount: len(model.Edges),
	}
	cachedRender := renderer.RenderFrameWithStats(cachedPix, stride, model, cam, 1.0, hud, face, true)
	t0 := time.Now()
	cap3d.BlitToSurface(surf, cachedPix, rw, rh, stride)
	cachedBlitMs := float64(time.Since(t0).Microseconds()) / 1000.0

	fmt.Fprintf(out, "\n[A] Cached Go heap buffer (normal write-back RAM):\n")
	fmt.Fprintf(out, "    Read speed:   %.1f MB/s\n", heapMBps)
	fmt.Fprintf(out, "    CPU-3D total: %.2f ms (clear+z %.2f | wire %.2f | torus %.2f | nodes %.2f | hud %.2f; %d/%d tris, %d px)\n",
		cachedRender.TotalMs, cachedRender.ClearZMs, cachedRender.WireframeMs, cachedRender.TorusMs, cachedRender.NodesMs, cachedRender.HUDMs,
		cachedRender.TrisDrawn, cachedRender.TrisSubmitted, cachedRender.PixelsWritten)
	fmt.Fprintf(out, "    BlitToSurface: %.2f ms (%dx%d -> %dx%d, %.2fM byte reads)\n",
		cachedBlitMs, rw, rh, sz.X, sz.Y, float64(sz.X*sz.Y*3)/1e6)

	g, err := findAGX(ctx, env)
	if err != nil {
		fmt.Fprintf(out, "\n[B] AGX gpu0: unavailable (%v)\n", err)
		return nil
	}
	fb, err := g.NewFrameBuffer(ctx, rw, rh)
	if err != nil {
		fmt.Fprintf(out, "\n[B] AGX FrameBuffer: %v\n", err)
		return nil
	}
	defer fb.Close(context.WithoutCancel(ctx))

	dmaPix := fb.Bytes()
	dmaMBps := cap3d.MeasureByteReadMBps(dmaPix)
	vm0, vmO0, kern0 := fb.DiagStats()

	const bgBGRA uint32 = 0xff0f121b
	tGPU := time.Now()
	st, err := fb.ClearAndStrip(ctx, bgBGRA, 0xff104060, 6)
	agxMs := float64(time.Since(tGPU).Microseconds()) / 1000.0
	if err != nil {
		fmt.Fprintf(out, "\n[B] AGX ClearAndStrip failed: %v\n", err)
		return nil
	}
	vm1, vmO1, kern1 := fb.DiagStats()
	dmaGrowthKB := float64((vm1+kern1)-(vm0+kern0)) / 1024.0

	hud.Backend = "Apple M1 Pro AGX G13S"
	hud.AGXActive = true
	hud.AGXStamp = st.Stamp
	hud.AGXElapsed = float64(st.Elapsed.Microseconds()) / 1000.0
	dmaRender := renderer.RenderFrameWithStats(dmaPix, fb.Stride(), model, cam, 1.0, hud, face, false)
	t1 := time.Now()
	cap3d.BlitToSurface(surf, dmaPix, rw, rh, fb.Stride())
	dmaBlitMs := float64(time.Since(t1).Microseconds()) / 1000.0

	fmt.Fprintf(out, "\n[B] AGX UAT DMA buffer (current agx demo path):\n")
	fmt.Fprintf(out, "    Read speed:   %.1f MB/s (%.1fx slower than cached RAM)\n", dmaMBps, heapMBps/max(dmaMBps, 0.001))
	fmt.Fprintf(out, "    AGX GPU pass: %.2f ms (stamp %#x, clear+6px strip ONLY)\n", agxMs, st.Stamp)
	fmt.Fprintf(out, "    CPU-3D total: %.2f ms (zbuf %.2f | wire %.2f | torus %.2f | nodes %.2f | hud %.2f) [%.1fx vs cached]\n",
		dmaRender.TotalMs, dmaRender.ClearZMs, dmaRender.WireframeMs, dmaRender.TorusMs, dmaRender.NodesMs, dmaRender.HUDMs,
		dmaRender.TotalMs/max(cachedRender.TotalMs, 0.001))
	fmt.Fprintf(out, "    BlitToSurface: %.2f ms [%.1fx slower than cached!]\n",
		dmaBlitMs, dmaBlitMs/max(cachedBlitMs, 0.001))
	fmt.Fprintf(out, "    DMA growth:   +%.1f KiB per ClearAndStrip (VM %d->%d objs, VM +%d KiB, Kern +%d KiB)\n",
		dmaGrowthKB, vmO0, vmO1, (vm1-vm0)/1024, (kern1-kern0)/1024)
	fmt.Fprintf(out, "    Est. demo FPS (excl. Present): cached=%.1f FPS vs AGX-DMA=%.2f FPS\n",
		1000.0/max(cachedRender.TotalMs+cachedBlitMs, 0.001),
		1000.0/max(agxMs+dmaRender.TotalMs+dmaBlitMs, 0.001))
	return nil
}
