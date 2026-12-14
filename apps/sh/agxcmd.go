package sh

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"godeep/drivers/apple/agx"
	"godeep/kernel/font"
	"godeep/kernel/proc"
	"godeep/pkg/cap3d"
)

func init() {
	builtins["agx"] = builtin{"agx [status | test [N] | demo [SECONDS] | log]: the Apple AGX GPU on the Mac (agx test runs compute shaders; agx demo renders the 3D WebGL/SQLite capability graph + Torus-Knot showcase)", agxCmd}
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
	return fmt.Errorf("agx: unknown %q (use status, test [N], demo [SECONDS], or log)", sub)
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
	if agxFB != nil {
		pix = agxFB.Bytes()
		stride = agxFB.Stride()
	} else {
		pix = make([]byte, stride*rh)
	}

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
	start := time.Now()
	frames := 0
	var lastStamp uint32
	var lastGPUMs float64
	var gpuPasses int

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

		tSec := time.Since(start).Seconds()
		if autoOrbit {
			cam.YawDeg = -128 + tSec*22.0
		}

		clearCPU := true
		if agxFB != nil {
			waveSeed := 0xff104060 + uint32(frames*0x00030507)
			st, err := agxFB.ClearAndStrip(runCtx, bgBGRA, waveSeed, 6)
			if err == nil {
				clearCPU = false
				lastStamp = st.Stamp
				lastGPUMs = float64(st.Elapsed.Microseconds()) / 1000.0
				gpuPasses++
			}
		}

		fps := 0.0
		if tSec > 0.05 {
			fps = float64(frames) / tSec
		}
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
		}
		renderer.RenderFrame(pix, stride, model, cam, tSec, hud, face, clearCPU)
		cap3d.BlitToSurface(surf, pix, rw, rh, stride)
		if err := surf.Present(runCtx, surf.Bounds()); err != nil {
			if runCtx.Err() != nil {
				break
			}
			return err
		}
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
	return nil
}
