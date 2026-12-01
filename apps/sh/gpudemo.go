package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"strconv"
	"time"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
)

// gpu demo / gpu bench: the 2D toolkit (kernel/gpu draw.go) on the real
// display. demo animates every primitive full screen until ^C or SECONDS;
// bench times each one and prints operations per second, including the
// same work spread over every core (gpu.Bands).

func gpuDemo(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	secs := 0.0
	if len(args) == 1 {
		v, err := strconv.ParseFloat(args[0], 64)
		if err != nil || v <= 0 {
			return fmt.Errorf("bad SECONDS %q", args[0])
		}
		secs = v
	} else if len(args) > 1 {
		return errors.New("usage: gpu demo [SECONDS]")
	}
	d, name, err := findDisplay(env)
	if err != nil {
		return err
	}
	// the surface outlives the drawing loop: freed when this returns, not
	// when the time is up (a frame may still be drawing into it then)
	sctx, release := context.WithCancel(ctx)
	defer release()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if secs > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(secs*float64(time.Second)))
		defer cancel()
	}
	stopped := make(chan struct{})
	if env.TTY != nil {
		intr := env.TTY.Interrupts()
		p.Go(func(context.Context) {
			select {
			case <-intr:
				close(stopped)
				cancel()
			case <-ctx.Done():
			}
		})
	}
	sz := d.Size()
	s, err := d.NewSurface(sctx, sz.X, sz.Y)
	if err != nil {
		return err
	}
	if err := d.Show(ctx, s); err != nil {
		return err
	}
	face, err := font.UI(float64(max(14, sz.Y/40)))
	if err != nil {
		return err
	}
	start := time.Now()
	frames := 0
	var drawT, presentT time.Duration
	for ctx.Err() == nil {
		t0 := time.Now()
		t := time.Since(start).Seconds()
		if err := demoFrame(ctx, p, s, face, t, frames, drawT, presentT); err != nil {
			break
		}
		t1 := time.Now()
		if err := s.Present(ctx, s.Bounds()); err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		frames++
		drawT += t1.Sub(t0)
		presentT += time.Since(t1)
	}
	el := time.Since(start)
	fmt.Fprintf(env.out(), "gpu demo on %s %dx%d: %d frames in %v, %.1f fps (draw %v, present %v a frame; %d cores)\n",
		name, sz.X, sz.Y, frames, el.Round(time.Millisecond), float64(frames)/el.Seconds(),
		avg(drawT, frames), avg(presentT, frames), runtime.GOMAXPROCS(0))
	return nil
}

func avg(d time.Duration, n int) time.Duration {
	if n == 0 {
		return 0
	}
	return (d / time.Duration(n)).Round(10 * time.Microsecond)
}

// demoFrame draws one frame at time t (seconds).
func demoFrame(ctx context.Context, p *proc.Proc, s gpu.Surface, face *font.Face, t float64, frame int, drawT, presentT time.Duration) error {
	b := s.Bounds()
	w, h := float32(b.Dx()), float32(b.Dy())
	// the background: a vertical gradient, drawn on every core
	if err := gpu.Bands(ctx, p, b, func(band image.Rectangle) {
		gpu.Gradient(s, band.Intersect(b), shade(b, band.Min.Y, t), shade(b, band.Max.Y, t), true)
	}); err != nil {
		return err
	}
	// a fan of anti-aliased lines
	cx, cy := w/2, h/2
	for i := range 36 {
		a := float64(i)*math.Pi/18 + t/3
		r := float32(math.Min(float64(w), float64(h))) * 0.45
		c := hsv(float64(i)/36+t/10, 0.6, 1, 0x90)
		gpu.Line(s, cx, cy, cx+r*float32(math.Cos(a)), cy+r*float32(math.Sin(a)), 1.5, c)
	}
	// bouncing translucent circles
	for i := range 12 {
		fi := float64(i)
		x := w * float32(0.5+0.42*math.Sin(t*(0.7+fi*0.11)+fi))
		y := h * float32(0.5+0.40*math.Cos(t*(0.9+fi*0.07)+fi*2))
		r := float32(20 + 25*math.Sin(t+fi)*math.Sin(t+fi) + float64(h)/30)
		gpu.Circle(s, x, y, r, hsv(fi/12+t/20, 0.8, 1, 0xa0))
		gpu.Ring(s, x, y, r, 2, color.NRGBA{0xff, 0xff, 0xff, 0x60})
	}
	// a rotating star (a path with curves' cousin: a polygon)
	var star gpu.Path
	for i := range 10 {
		a := float64(i)*math.Pi/5 - t
		r := float64(h) / 7
		if i%2 == 1 {
			r *= 0.45
		}
		x, y := float32(float64(cx)+r*math.Cos(a)), float32(float64(cy)+r*math.Sin(a))
		if i == 0 {
			star.MoveTo(x, y)
		} else {
			star.LineTo(x, y)
		}
	}
	star.Close()
	gpu.FillPath(s, &star, color.NRGBA{0xff, 0xd7, 0x40, 0xe0})
	// an info panel: rounded, translucent, with text
	panel := image.Rect(16, 16, 16+face.Advance*34, 16+face.Height*5)
	gpu.FillRoundRect(s, panel, float32(face.Height)/2, color.NRGBA{0x10, 0x14, 0x24, 0xc0})
	lines := []string{
		"godeep 2D",
		fmt.Sprintf("%dx%d, %d cores", b.Dx(), b.Dy(), runtime.GOMAXPROCS(0)),
		fmt.Sprintf("frame %d", frame),
		fmt.Sprintf("draw %v  present %v", avg(drawT, frame), avg(presentT, frame)),
	}
	for i, l := range lines {
		st := font.Regular
		if i == 0 {
			st = font.Bold
		}
		face.String(s.Pix(), s.Stride(), b, panel.Min.X+face.Advance, panel.Min.Y+face.Height/2+i*face.Height, l, st, color.RGBA{0xe0, 0xe6, 0xff, 0xff})
	}
	return nil
}

// shade is the background's color at row y.
func shade(b image.Rectangle, y int, t float64) color.NRGBA {
	f := float64(y-b.Min.Y) / float64(max(1, b.Dy()))
	return hsv(0.62+0.08*math.Sin(t/4)+0.1*f, 0.55, 0.18+0.25*f, 0xff)
}

// hsv converts hue (0..1, wrapping), saturation and value to a color.
func hsv(hue, sat, val float64, a uint8) color.NRGBA {
	hue -= math.Floor(hue)
	i := math.Floor(hue * 6)
	f := hue*6 - i
	p, q, t := val*(1-sat), val*(1-f*sat), val*(1-(1-f)*sat)
	var r, g, b float64
	switch int(i) % 6 {
	case 0:
		r, g, b = val, t, p
	case 1:
		r, g, b = q, val, p
	case 2:
		r, g, b = p, val, t
	case 3:
		r, g, b = p, q, val
	case 4:
		r, g, b = t, p, val
	default:
		r, g, b = val, p, q
	}
	return color.NRGBA{uint8(r * 255), uint8(g * 255), uint8(b * 255), a}
}

// gpuBench times the 2D primitives on an off-screen surface the size of
// the display (or 1920x1080 with no display) and prints them.
func gpuBench(ctx context.Context, env Env, p *proc.Proc, _ []string) error {
	sz := image.Pt(1920, 1080)
	var s gpu.Surface
	onDisplay := false
	if d, _, err := findDisplay(env); err == nil {
		onDisplay = true
		sz = d.Size()
		if s, err = d.NewSurface(ctx, sz.X, sz.Y); err != nil {
			return err
		}
	} else {
		s = &offscreen{b: image.Rect(0, 0, sz.X, sz.Y), pix: make([]byte, 4*sz.X*sz.Y)}
	}
	b := s.Bounds()
	mp := float64(b.Dx()*b.Dy()) / 1e6
	run := func(name string, fn func() error) error {
		n, start := 0, time.Now()
		for time.Since(start) < 300*time.Millisecond {
			if err := fn(); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n++
		}
		per := time.Since(start) / time.Duration(n)
		fmt.Fprintf(env.out(), "%-34s %10v  %8.0f/s\n", name, per.Round(time.Microsecond), float64(time.Second)/float64(per))
		return nil
	}
	fmt.Fprintf(env.out(), "%dx%d (%.1f Mpixel), %d cores\n", b.Dx(), b.Dy(), mp, runtime.GOMAXPROCS(0))
	blue := color.NRGBA{0x20, 0x40, 0xff, 0x80}
	steps := []struct {
		name string
		fn   func() error
	}{
		{"fill screen (opaque)", func() error { gpu.Fill(s, b, color.RGBA{1, 2, 3, 0xff}); return nil }},
		{"blend screen (alpha), 1 core", func() error { gpu.Blend(s, b, blue); return nil }},
		{"blend screen (alpha), all cores", func() error {
			return gpu.Bands(ctx, p, b, func(r image.Rectangle) { gpu.Blend(s, r, blue) })
		}},
		{"gradient screen, 1 core", func() error {
			gpu.Gradient(s, b, color.NRGBA{A: 0xff}, color.NRGBA{0xff, 0xff, 0xff, 0xff}, true)
			return nil
		}},
		{"scroll screen by one line (copy)", func() error { gpu.CopyRect(s, b.Add(image.Pt(0, 20)), b.Min); return nil }},
		{"circle r=100 (anti-aliased)", func() error { gpu.Circle(s, 300, 300, 100, blue); return nil }},
		{"line 500px w=2 (anti-aliased)", func() error { gpu.Line(s, 10, 10, 410, 310, 2, blue); return nil }},
		{"rounded rect 400x300", func() error { gpu.FillRoundRect(s, image.Rect(50, 50, 450, 350), 24, blue); return nil }},
	}
	for _, st := range steps {
		if err := run(st.name, st.fn); err != nil {
			return err
		}
	}
	if onDisplay { // the surface isn't showing: this is the upload alone
		if err := run("upload full screen to the device", func() error { return s.Present(ctx, b) }); err != nil {
			return err
		}
	}
	return nil
}

// offscreen is an off-screen gpu.Surface (gpu bench without a display).
type offscreen struct {
	b   image.Rectangle
	pix []byte
}

func (m *offscreen) Bounds() image.Rectangle                        { return m.b }
func (m *offscreen) Pix() []byte                                    { return m.pix }
func (m *offscreen) Stride() int                                    { return 4 * m.b.Dx() }
func (m *offscreen) Present(context.Context, image.Rectangle) error { return nil }
