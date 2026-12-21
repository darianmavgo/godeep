package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/agx"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/pkg/cap3d"
)

func init() {
	builtins["agx"] = builtin{"agx [status | test [N] | test3d | demo [SECONDS] | diag | log]: the Apple AGX GPU on the Mac (agx test runs compute shaders; agx test3d runs Stage 5 3D tiler/fragment clear; agx demo renders the 3D capability graph with live diagnostics; agx diag benchmarks DMA vs cached RAM and render phases)", agxCmd}
}

// agxControl is what gpu0 offers (drivers/apple/agx *GPU).
type agxControl interface {
	Devices() []string
	Log() []string
	WaitReady(ctx context.Context) error
	SelfTest(ctx context.Context, count int) (string, error)
	SelfTest3D(ctx context.Context) (string, error)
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
	case "test3d":
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		note, err := g.SelfTest3D(tctx)
		if err != nil {
			fmt.Fprintln(out, strings.Join(g.Devices(), "\n"))
			return err
		}
		fmt.Fprintln(out, note)
		return nil
	}
	return fmt.Errorf("agx: unknown %q (use status, test [N], test3d, demo [SECONDS], diag, or log)", sub)
}

// chooseRenderSize picks the crispest fast render resolution for disp:
// exact half-panel logical Retina resolution (e.g. 1728×1117 -> 3456×2234 via
// fast 64-bit 2× blit) on 2× HiDPI displays, or native 1:1 on 1× displays.
func chooseRenderSize(disp gpu.Display, sz image.Point) (rw, rh int) {
	scale := 1
	if sc, ok := disp.(gpu.Scaler); ok && sc.Scale() >= 2 {
		scale = sc.Scale()
	} else if sz.X >= 2560 && sz.X%2 == 0 && sz.Y%2 == 0 {
		scale = 2
	}
	if scale == 2 && sz.X%2 == 0 && sz.Y%2 == 0 {
		return sz.X / 2, sz.Y / 2
	}
	rw, rh = sz.X, sz.Y
	if rw > 1920 {
		rw = 1920
	}
	if rh > 1200 {
		rh = 1200
	}
	return rw, rh
}

// agxDemo displays the embedded SQLite 3D Capability Graph (from
// docs/capability3d/godeep_capability_3d.sqlite) + rotating per-pixel Phong
// Torus-Knot showcase directly on the display. Rendering runs in cached Go RAM
// (avoiding Apple M1 Pro NormalNC DMA read stalls) while gpu0 executes a real
// G13S ShaderSeq32 compute wave strip into a compact UAT-mapped GPU buffer.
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

	// Render at crisp HiDPI logical resolution (e.g. 1728×1117 on 3456×2234
	// MacBook Pro Retina -> fast 64-bit 2× integer blit) in cached Go heap RAM.
	sz := disp.Size()
	rw, rh := chooseRenderSize(disp, sz)

	surf, err := disp.NewSurface(sctx, sz.X, sz.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(runCtx, surf); err != nil {
		return err
	}

	fontPt := 15.0
	if rw >= 1400 {
		fontPt = 17.0
	}
	face, _ := font.UI(fontPt)
	renderer := cap3d.NewRenderer(rw, rh)

	const agxStripRows = 6
	var agxStripFB *agx.FrameBuffer
	backend := fmt.Sprintf("CPU (%d cores)", runtime.GOMAXPROCS(0))
	if g, err := findAGX(runCtx, env); err == nil {
		if fb, err := g.NewFrameBuffer(runCtx, rw, agxStripRows); err == nil {
			agxStripFB = fb
		}
	}

	// Render into normal write-back cached Go heap memory so CPU 3D raster,
	// HUD alpha-blending, and direct DCP upload run at full L1/L2/SLC speed.
	stride := rw * 4
	pix := make([]byte, stride*rh)
	scaledPresenter, useDirectScale := surf.(gpu.ScaledPresenter)
	pixBacking := "Go heap (cached write-back RAM)"
	if useDirectScale {
		pixBacking = "Go heap -> DCP HW 2x async 120Hz"
	}

	// Async double-buffered AGX compute worker so real G13S ShaderSeq32 passes
	// run continuously on the GPU in parallel with CPU 3D rasterization and
	// DCP scanout, adding 0 ms stall to the 120 FPS frame loop.
	type agxWaveSnapshot struct {
		strip      []byte
		stamp      uint32
		gpuMs      float64
		passes     int
		dmaTotalMB float64
		dmaLeakKB  float64
		vmObjs     int
	}
	var (
		waveMu   sync.Mutex
		waveSnap agxWaveSnapshot
		waveKick chan uint32
		waveWG   sync.WaitGroup
	)
	if agxStripFB != nil {
		vmB, vmO, kernB := agxStripFB.DiagStats()
		prevDMA := vmB + kernB
		waveSnap.dmaTotalMB = float64(prevDMA) / (1024 * 1024)
		waveSnap.vmObjs = vmO

		waveKick = make(chan uint32, 1)
		bufA := make([]byte, len(agxStripFB.Bytes()))
		bufB := make([]byte, len(agxStripFB.Bytes()))
		waveWG.Add(1)
		go func() {
			defer waveWG.Done()
			staging := bufA
			live := bufB
			for {
				select {
				case <-runCtx.Done():
					return
				case seed := <-waveKick:
					st, err := agxStripFB.ComputeWave(runCtx, seed)
					if err != nil {
						continue
					}
					copy(staging, agxStripFB.Bytes())
					vmB, vmO, kernB := agxStripFB.DiagStats()
					curDMA := vmB + kernB
					leakKB := float64(curDMA-prevDMA) / 1024.0
					prevDMA = curDMA

					waveMu.Lock()
					waveSnap.strip = staging
					waveSnap.stamp = st.Stamp
					waveSnap.gpuMs = float64(st.Elapsed.Microseconds()) / 1000.0
					waveSnap.passes++
					waveSnap.dmaTotalMB = float64(curDMA) / (1024 * 1024)
					waveSnap.dmaLeakKB = leakKB
					waveSnap.vmObjs = vmO
					waveMu.Unlock()

					staging, live = live, staging
				}
			}
		}()
		defer func() {
			cancel()
			waveWG.Wait()
			_ = agxStripFB.Close(context.WithoutCancel(ctx))
		}()
	}
	var stripReadBuf []byte
	if agxStripFB != nil {
		stripReadBuf = make([]byte, len(agxStripFB.Bytes()))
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
	topInset := 0
	if !notchRect.Empty() {
		topInset = int(math.Ceil(float64(notchRect.Max.Y)/syScale)) + 2
	}
	notchClipHUD := !notchRect.Empty() && notchRect.Max.Y > int(float64(topInset)*syScale)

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
	if agxStripFB != nil {
		waveMu.Lock()
		diag.DMATotalMB = waveSnap.dmaTotalMB
		diag.VMObjs = waveSnap.vmObjs
		waveMu.Unlock()
	}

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

		agxMs := 0.0
		var liveStrip []byte
		if agxStripFB != nil {
			waveSeed := 0xff104060 + uint32(frames*0x00030507)
			// Non-blocking kick to async AGX compute worker (0 ms frame stall).
			select {
			case waveKick <- waveSeed:
			default:
			}
			waveMu.Lock()
			if len(waveSnap.strip) > 0 {
				copy(stripReadBuf, waveSnap.strip)
				liveStrip = stripReadBuf
			}
			lastStamp = waveSnap.stamp
			lastGPUMs = waveSnap.gpuMs
			gpuPasses = waveSnap.passes
			diag.DMALeakKBPerFrame = waveSnap.dmaLeakKB
			diag.DMATotalMB = waveSnap.dmaTotalMB
			diag.VMObjs = waveSnap.vmObjs
			waveMu.Unlock()
		}

		fps := 0.0
		if tSec > 0.05 {
			fps = float64(frames) / tSec
		}
		diag.AGXClearMs = agxMs
		hud := cap3d.HUD{
			Backend:      backend,
			Preset:       preset,
			FPS:          fps,
			AGXStamp:     lastStamp,
			AGXElapsed:   lastGPUMs,
			AGXActive:    agxStripFB != nil && gpuPasses > 0,
			AGXStrip:     liveStrip,
			AGXStripRows: agxStripRows,
			TopInset:     topInset,
			ShowTorus:    showTorus,
			AutoOrbit:    autoOrbit,
			NodeCount:    len(model.Nodes),
			EdgeCount:    len(model.Edges),
			Diag:         diag,
		}
		rstats := renderer.RenderFrameWithStats(pix, stride, model, cam, tSec, hud, face, true)
		cpuMs := rstats.TotalMs

		var blitMs, presentMs float64
		if useDirectScale {
			tPres := time.Now()
			if err := scaledPresenter.PresentScaled(runCtx, pix, rw, rh, stride); err != nil {
				if runCtx.Err() != nil {
					break
				}
				return err
			}
			presentMs = float64(time.Since(tPres).Microseconds()) / 1000.0
		} else {
			tBlit := time.Now()
			cap3d.BlitToSurface(surf, pix, rw, rh, stride)
			blitMs = float64(time.Since(tBlit).Microseconds()) / 1000.0

			tPres := time.Now()
			if err := surf.Present(runCtx, surf.Bounds()); err != nil {
				if runCtx.Err() != nil {
					break
				}
				return err
			}
			presentMs = float64(time.Since(tPres).Microseconds()) / 1000.0
		}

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
	rw, rh := chooseRenderSize(disp, sz)

	var notchRect image.Rectangle
	if n, ok := disp.(gpu.Notch); ok {
		notchRect = n.NotchRect()
	}
	syScale := float64(sz.Y) / float64(rh)
	topInset := 0
	if !notchRect.Empty() {
		topInset = int(math.Ceil(float64(notchRect.Max.Y)/syScale)) + 2
	}
	notchClipHUD := !notchRect.Empty() && notchRect.Max.Y > int(float64(topInset)*syScale)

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
	// Warm up 1 pass then measure steady-state 2nd pass to verify 0 KiB/frame DMA reuse.
	const bgBGRA uint32 = 0xff0f121b
	if _, err := fb.ClearAndStrip(ctx, bgBGRA, 0xff104060, 6); err != nil {
		fmt.Fprintf(out, "\n[B] AGX ClearAndStrip warm-up failed: %v\n", err)
		return nil
	}
	vm0, vmO0, kern0 := fb.DiagStats()
	tGPU := time.Now()
	st, err := fb.ClearAndStrip(ctx, bgBGRA, 0xff134567, 6)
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
