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
	"strings"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
)

// silicon: a live map of the machine's chip, full screen. The CPU block
// shows each core's real load (dev.CPULoad); the coprocessor blocks (GPU,
// DCP, SMC, NVMe, SIO, radios, ANE, ISP) show their driver's state and
// lsdev lines, and the newest kernel-log lines each one wrote. Every log
// line a block writes flashes it and sends a pulse along the fabric to the
// CPUs: what the firmware is saying, as it says it. Nothing is invented:
// a block with no device says so.

func init() {
	builtins["silicon"] = builtin{"silicon [SECONDS]: a live map of the chip, full screen: each core's load, every coprocessor's state and firmware chatter, pulses on the fabric as they talk (^C stops)", siliconCmd}
}

// chipBlock is one coprocessor on the map and how to find its device.
type chipBlock struct {
	title, sub string
	compats    []string // a device with one of these compatibles…
	names      []string // …or a name with one of these prefixes
}

var chipGPU = chipBlock{"GPU", "AGX G13X: 16 cores, its own ARM coprocessor and RTKit", []string{"apple,agx-t6000"}, []string{"gpu"}}
var chipDCP = chipBlock{"DCP", "display coprocessor: drives the 3456x2234 XDR panel", []string{"apple,t6000-dcp"}, []string{"dcp"}}

var chipTiles = []chipBlock{
	{"SMC", "power, thermals, battery", []string{"apple,t6000-smc"}, nil},
	{"ANS", "NVMe storage", []string{"apple,t6000-nvme-ans2"}, []string{"nvme"}},
	{"SIO", "audio / serial DMA", []string{"apple,t6000-sio"}, nil},
	{"Bluetooth", "BCM4387", nil, []string{"bt"}},
	{"Wi-Fi", "BCM4387", nil, []string{"wlan"}},
	{"ANE", "neural engine", []string{"apple,t6000-ane"}, []string{"ane"}},
	{"ISP", "camera", []string{"apple,t6000-isp"}, []string{"isp"}},
}

// chipMap is where everything goes on a w×h screen.
type chipMap struct {
	Header           image.Rectangle
	CPU, GPU, DCP    image.Rectangle
	Tiles            []image.Rectangle
	BusY             int // the fabric: a horizontal line between the rows
	BusMinX, BusMaxX int
	Size             image.Point // the whole screen
}

// layoutChip places the blocks: a header, CPU / GPU / DCP across the
// middle, n tiles along the bottom, the fabric in the gap between.
func layoutChip(w, h, n int) chipMap {
	m := max(4, min(w, h)/40)
	c := chipMap{Size: image.Pt(w, h)}
	c.Header = image.Rect(m, m, w-m, m+h*7/100)
	top := c.Header.Max.Y + m/2
	mid := top + (h-top)*64/100
	inner := w - 2*m - 2*m // three columns, two gaps
	cw := inner * 30 / 100
	gw := inner * 38 / 100
	dw := inner - cw - gw
	c.CPU = image.Rect(m, top, m+cw, mid)
	c.GPU = image.Rect(c.CPU.Max.X+m, top, c.CPU.Max.X+m+gw, mid)
	c.DCP = image.Rect(c.GPU.Max.X+m, top, c.GPU.Max.X+m+dw, mid)
	gap := 3 * m
	c.BusY = mid + gap/2
	c.BusMinX, c.BusMaxX = m, w-m
	ty := mid + gap
	if n > 0 {
		tw := (w - 2*m - (n-1)*m/2) / n
		for i := range n {
			x := m + i*(tw+m/2)
			c.Tiles = append(c.Tiles, image.Rect(x, ty, x+tw, h-m))
		}
	}
	return c
}

// logSource is the device a kernel-log line came from ("dcp0" for
// "[  0.035] dcp0: fw: …") and the rest of the line, or "" if the line
// doesn't start with a device name.
func logSource(line string) (name, text string) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "[") {
		if i := strings.IndexByte(line, ']'); i > 0 {
			line = strings.TrimSpace(line[i+1:])
		}
	}
	i := strings.Index(line, ": ")
	if i <= 0 || i > 16 || strings.ContainsAny(line[:i], " \t[]") {
		return "", ""
	}
	return line[:i], strings.TrimSpace(line[i+2:])
}

// fitText cuts s to at most width pixels by width(…), ending it with "…".
func fitText(s string, width int, measure func(string) int) string {
	if measure(s) <= width {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi { // the longest prefix that fits with the ellipsis
		mid := (lo + hi + 1) / 2
		if measure(string(r[:mid])+"…") <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ""
	}
	return string(r[:lo]) + "…"
}

// devSnap is a device's state as the poller last saw it.
type devSnap struct {
	name, compat string
	state        dev.State
	err          error
	lines        []string
}

func (b chipBlock) find(list []devSnap) (devSnap, bool) {
	for _, c := range b.compats {
		for _, d := range list {
			if d.compat == c {
				return d, true
			}
		}
	}
	for _, n := range b.names {
		for _, d := range list {
			if strings.HasPrefix(d.name, n) {
				return d, true
			}
		}
	}
	return devSnap{}, false
}

func pollDevices(env Env) []devSnap {
	var out []devSnap
	for _, s := range env.Dev.List() {
		d := devSnap{name: s.Name, compat: s.Compatible, state: s.State, err: s.Err}
		if l, ok := s.Service.(dev.Lister); ok && s.State == dev.Ready {
			d.lines = l.Devices()
		}
		out = append(out, d)
	}
	return out
}

type logEvent struct{ name, text string }

type pulse struct {
	from  image.Point // where it leaves its block
	start time.Time
	c     color.NRGBA
}

func siliconCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	secs := 0.0
	if len(args) == 1 {
		v, err := strconv.ParseFloat(args[0], 64)
		if err != nil || v <= 0 {
			return fmt.Errorf("bad SECONDS %q", args[0])
		}
		secs = v
	} else if len(args) > 1 {
		return errors.New("usage: silicon [SECONDS]")
	}
	if env.Dev == nil {
		return errors.New("no devices")
	}
	settleDisplays(ctx, env, 3*time.Second) // dcp0 over xnufb, as the desktop does
	d, _, err := findDisplay(env)
	if err != nil {
		return err
	}
	if env.Log != nil {
		sz := d.Size()
		env.Log.Printf("silicon: started on %dx%d", sz.X, sz.Y)
	}
	sctx, release := context.WithCancel(ctx)
	defer release()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if secs > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(secs*float64(time.Second)))
		defer cancel()
	}
	if env.TTY != nil {
		intr := env.TTY.Interrupts()
		p.Go(func(context.Context) {
			select {
			case <-intr:
				if env.Log != nil {
					env.Log.Printf("silicon: ^C")
				}
				cancel()
			case <-ctx.Done():
			}
		})
	}
	// the devices, polled once a second (SMC's lines are mailbox reads)
	snaps := make(chan []devSnap, 1)
	poll := func() {
		s := pollDevices(env)
		select {
		case <-snaps:
		default:
		}
		snaps <- s
	}
	poll()
	p.Go(func(context.Context) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				poll()
			}
		}
	})
	// the kernel log, line by line, as devices write it
	events := make(chan logEvent, 256)
	if env.Log != nil {
		follow := env.Log.Follow(ctx)
		p.Go(func(context.Context) {
			for chunk := range follow {
				for _, l := range strings.Split(string(chunk), "\n") {
					if n, t := logSource(l); n != "" {
						select {
						case events <- logEvent{n, t}:
						default: // a flood: the map keeps up, the pulses don't
						}
					}
				}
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
	unit := max(12.0, float64(sz.Y)/90)
	faces := struct{ big, med, small, mono *font.Face }{}
	for _, f := range []struct {
		dst  **font.Face
		size float64
		mono bool
	}{{&faces.big, unit * 2.4, false}, {&faces.med, unit * 1.35, false}, {&faces.small, unit, false}, {&faces.mono, unit * 0.9, true}} {
		var err error
		if f.mono {
			*f.dst, err = font.Mono(f.size)
		} else {
			*f.dst, err = font.UI(f.size)
		}
		if err != nil {
			return err
		}
	}
	v := &siliconView{env: env, p: p, s: s, f: faces.big, fm: faces.med, fs: faces.small, fo: faces.mono,
		m: layoutChip(sz.X, sz.Y, len(chipTiles)), start: time.Now(),
		recent: map[string][]string{}, active: map[string]time.Time{}, counts: map[string]int{}}
	if l := cpuLoad(env); l != nil {
		v.load = l
		v.idle0, v.t0 = l.CPUIdle(), time.Now()
		v.busy = make([]float64, len(v.idle0))
	}
	var devs []devSnap
	frames := 0
	// Paced, not flat out: a loop that keeps every core drawing leaves no
	// idle core to run the Mac's timeslice check (godeep.Retake), so the
	// keyboard's ^C and the GC's stop-the-world wait behind it.
	pace := time.NewTimer(0)
	defer pace.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-pace.C:
		}
		if ctx.Err() != nil {
			break
		}
		pace.Reset(max(siliconMinGap, siliconFrame-v.lastT))
		select {
		case devs = <-snaps:
		default:
		}
	drain:
		for {
			select {
			case e := <-events:
				v.note(e, devs)
			default:
				break drain
			}
		}
		t0 := time.Now()
		if err := v.frame(ctx, devs); err != nil {
			break
		}
		v.drawT = time.Since(t0)
		if err := s.Present(ctx, s.Bounds()); err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		v.lastT = time.Since(t0)
		frames++
		v.frames = frames
	}
	el := time.Since(v.start)
	msg := fmt.Sprintf("silicon: %d frames in %v, %.1f fps (last frame %v: drawn in %v, the rest presenting); %d log lines from devices",
		frames, el.Round(time.Millisecond), float64(frames)/el.Seconds(), v.lastT.Round(time.Millisecond), v.drawT.Round(100*time.Microsecond), v.total)
	if env.Log != nil {
		env.Log.Printf("%s", msg) // the screen goes back to the console after this
	}
	fmt.Fprintln(env.out(), msg)
	return nil
}

// Frame pacing: about 30 frames a second at most, and always a short gap
// between frames so other goroutines (the keyboard, the GC) get cores.
const (
	siliconFrame  = 33 * time.Millisecond
	siliconMinGap = 4 * time.Millisecond
)

// siliconView is the map's state between frames; one goroutine owns it.
type siliconView struct {
	env           Env
	p             *proc.Proc
	s             gpu.Surface
	f, fm, fs, fo *font.Face
	m             chipMap
	start         time.Time
	frames        int
	drawT         time.Duration
	lastT         time.Duration // the last frame, drawn and presented
	load          dev.CPULoad
	idle0         []time.Duration
	t0            time.Time
	busy          []float64
	recent        map[string][]string // device → its newest log lines
	active        map[string]time.Time
	counts        map[string]int
	total         int
	pulses        []pulse
	anchors       map[string]image.Point // device → where its pulses leave
	now           time.Time              // the frame's time: every band draws the same instant
}

// note takes one log line from a device: kept for its block, flashes it,
// and sends a pulse if the device is on the map.
func (v *siliconView) note(e logEvent, devs []devSnap) {
	r := append(v.recent[e.name], e.text)
	if len(r) > 12 {
		r = r[len(r)-12:]
	}
	v.recent[e.name] = r
	v.active[e.name] = time.Now()
	v.counts[e.name]++
	v.total++
	if a, ok := v.anchors[e.name]; ok && len(v.pulses) < 96 {
		v.pulses = append(v.pulses, pulse{from: a, start: time.Now(), c: hueColor(float64(len(e.name)*37%100)/100, 0xff)})
	}
}

var (
	cBG0    = color.NRGBA{0x05, 0x07, 0x10, 0xff}
	cBG1    = color.NRGBA{0x0c, 0x10, 0x22, 0xff}
	cPanel  = color.NRGBA{0x10, 0x16, 0x2a, 0xe8}
	cText   = color.RGBA{0xe6, 0xec, 0xff, 0xff}
	cDim    = color.RGBA{0x8a, 0x96, 0xb8, 0xff}
	cFaint  = color.RGBA{0x5a, 0x64, 0x80, 0xff}
	cReady  = color.NRGBA{0x3c, 0xe8, 0xc4, 0xff}
	cWait   = color.NRGBA{0xff, 0xb3, 0x3c, 0xff}
	cFail   = color.NRGBA{0xff, 0x4d, 0x6a, 0xff}
	cAbsent = color.NRGBA{0x50, 0x58, 0x70, 0xff}
)

func stateColor(st dev.State) color.NRGBA {
	switch st {
	case dev.Ready:
		return cReady
	case dev.Starting, dev.Waiting, dev.Restarting:
		return cWait
	case dev.Failed:
		return cFail
	}
	return cAbsent
}

func rgba(c color.NRGBA) color.RGBA { return color.RGBA{c.R, c.G, c.B, 0xff} }

func withA(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

func (v *siliconView) text(f *font.Face, x, y int, s string, st font.Style, c color.RGBA, maxW int) int {
	b := v.s.Bounds()
	if maxW > 0 {
		s = fitText(s, maxW, f.Width)
	}
	return f.String(v.s.Pix(), v.s.Stride(), b, x, y, s, st, c)
}

// frame updates the view once, then paints it on every core: each band
// paints the whole picture clipped to its rows. Painting only reads the
// view (font faces lock their own caches).
func (v *siliconView) frame(ctx context.Context, devs []devSnap) error {
	v.update(devs)
	return gpu.Bands(ctx, v.p, v.s.Bounds(), func(band image.Rectangle) {
		w := *v
		w.s = clipSurface{v.s, band}
		w.paint(devs)
	})
}

// update advances what changes between frames: the time, the CPUs' load,
// where pulses leave from and which pulses have arrived.
func (v *siliconView) update(devs []devSnap) {
	v.now = time.Now()
	if el := v.now.Sub(v.t0); v.load != nil && el >= 100*time.Millisecond {
		cur := v.load.CPUIdle()
		if len(cur) == len(v.idle0) {
			for i := range cur {
				busy := 1 - float64(cur[i]-v.idle0[i])/float64(el)
				busy = min(1, max(0, busy))
				v.busy[i] = v.busy[i]*0.6 + busy*0.4
			}
		}
		v.idle0, v.t0 = cur, v.now
	}
	r := v.m.CPU
	v.anchors = map[string]image.Point{"cpu": image.Pt((r.Min.X+r.Max.X)/2, r.Max.Y)}
	blocks := []chipBlock{chipGPU, chipDCP}
	rects := []image.Rectangle{v.m.GPU, v.m.DCP}
	for i, c := range chipTiles {
		if i < len(v.m.Tiles) {
			blocks, rects = append(blocks, c), append(rects, v.m.Tiles[i])
		}
	}
	for i, c := range blocks {
		if d, ok := c.find(devs); ok {
			r := rects[i]
			v.anchors[d.name] = image.Pt((r.Min.X+r.Max.X)/2, r.Min.Y)
			if r.Max.Y < v.m.BusY {
				v.anchors[d.name] = image.Pt((r.Min.X+r.Max.X)/2, r.Max.Y)
			}
		}
	}
	keep := v.pulses[:0]
	for _, pl := range v.pulses {
		if _, _, ok := v.pulseAt(pl); ok {
			keep = append(keep, pl)
		}
	}
	v.pulses = keep
}

// clipSurface is a surface seen through a rectangle: drawing on it
// touches only those pixels.
type clipSurface struct {
	gpu.Surface
	r image.Rectangle
}

func (c clipSurface) Bounds() image.Rectangle { return c.r }

func (v *siliconView) paint(devs []devSnap) {
	s, b := v.s, v.s.Bounds()
	full := image.Rectangle{Max: v.m.Size}
	t := v.now.Sub(v.start).Seconds()
	// the die: a dark gradient with the faint grid of a floor plan
	gpu.Gradient(s, b, mix(cBG0, cBG1, float64(b.Min.Y)/float64(full.Dy())), mix(cBG0, cBG1, float64(b.Max.Y)/float64(full.Dy())), true)
	step := max(8, full.Dy()/54)
	for y := b.Min.Y - b.Min.Y%step + step; y < b.Max.Y; y += step {
		gpu.Blend(s, image.Rect(b.Min.X, y, b.Max.X, y+1), color.NRGBA{0x30, 0x50, 0x90, 0x14})
	}
	for x := step; x < b.Max.X; x += step {
		gpu.Blend(s, image.Rect(x, b.Min.Y, x+1, b.Max.Y), color.NRGBA{0x30, 0x50, 0x90, 0x14})
	}
	v.header(t)
	v.fabric(t)
	v.cpu(t)
	gd, gok := chipGPU.find(devs)
	v.block(chipGPU, v.m.GPU, gd, gok, t, v.gpuArt)
	dd, dok := chipDCP.find(devs)
	v.block(chipDCP, v.m.DCP, dd, dok, t, v.dcpArt)
	for i, c := range chipTiles {
		if i < len(v.m.Tiles) {
			d, ok := c.find(devs)
			v.block(c, v.m.Tiles[i], d, ok, t, nil)
		}
	}
	v.drawPulses()
}

func (v *siliconView) header(t float64) {
	h := v.m.Header
	x := v.text(v.f, h.Min.X, h.Min.Y, "Apple M1 Pro", font.Bold, cText, 0)
	v.text(v.fm, x+v.f.Advance, h.Min.Y+(v.f.Height-v.fm.Height)/2+v.fm.Height/6, "running godeep: one Go program, ten cores, every coprocessor a goroutine away", font.Regular, cDim, h.Max.X-x-v.f.Advance)
	up := v.now.Sub(v.start).Truncate(time.Second)
	fps := 0.0
	if t > 0 {
		fps = float64(v.frames) / t
	}
	info := fmt.Sprintf("%d cores · %d goroutines · %.0f fps, %v a frame drawn on every core · %d firmware/driver lines in %v", runtime.GOMAXPROCS(0), runtime.NumGoroutine(), fps, v.drawT.Round(100*time.Microsecond), v.total, up)
	v.text(v.fs, h.Min.X, h.Min.Y+v.f.Height+v.fs.Height/4, info, font.Regular, cFaint, h.Dx())
}

// fabric draws the bus and each block's link to it.
func (v *siliconView) fabric(t float64) {
	y := v.m.BusY
	w := max(2, v.fs.Height/8)
	gpu.Blend(v.s, image.Rect(v.m.BusMinX, y-w/2, v.m.BusMaxX, y-w/2+w), color.NRGBA{0x40, 0x70, 0xc0, 0x70})
	// a slow shimmer along the bus
	sx := v.m.BusMinX + int(float64(v.m.BusMaxX-v.m.BusMinX)*(0.5+0.5*math.Sin(t*0.7)))
	gpu.Circle(v.s, float32(sx), float32(y), float32(w*3), color.NRGBA{0x80, 0xb0, 0xff, 0x30})
	links := []image.Rectangle{v.m.CPU, v.m.GPU, v.m.DCP}
	links = append(links, v.m.Tiles...)
	for i, r := range links {
		cx := (r.Min.X + r.Max.X) / 2
		y0, y1 := r.Max.Y, y
		if i >= 3 {
			y0, y1 = y, r.Min.Y
		}
		gpu.Blend(v.s, image.Rect(cx-w/2, y0, cx-w/2+w, y1), color.NRGBA{0x40, 0x70, 0xc0, 0x60})
	}
}

func (v *siliconView) panel(r image.Rectangle, edge color.NRGBA, glow float64) {
	rad := float32(v.fs.Height) * 0.8
	if glow > 0 {
		for i := 3; i >= 1; i-- {
			g := r.Inset(-i * v.fs.Height / 6)
			gpu.FillRoundRect(v.s, g, rad+float32(i*v.fs.Height/6), withA(edge, uint8(glow*float64(0x20)/float64(i))))
		}
	}
	gpu.FillRoundRect(v.s, r, rad, withA(edge, uint8(0x50+glow*0x80)))
	gpu.FillRoundRect(v.s, r.Inset(max(2, v.fs.Height/10)), rad-2, cPanel)
}

// cpu draws the ten cores, each with its real load.
func (v *siliconView) cpu(t float64) {
	r := v.m.CPU
	v.panel(r, color.NRGBA{0x7a, 0x8c, 0xff, 0xff}, 0.25)
	pad := v.fs.Height
	v.text(v.fm, r.Min.X+pad, r.Min.Y+pad*2/3, "CPU", font.Bold, cText, 0)
	if v.load == nil && len(v.busy) == 0 {
		v.text(v.fs, r.Min.X+pad, r.Min.Y+pad*2/3+v.fm.Height, "this board reports no per-core load", font.Regular, cDim, r.Dx()-2*pad)
		return
	}
	total := 0.0
	for _, b := range v.busy {
		total += b
	}
	v.text(v.fs, r.Min.X+pad, r.Min.Y+pad*2/3+v.fm.Height, fmt.Sprintf("%d cores · %.1f busy · drawing this screen is part of it", len(v.busy), total), font.Regular, cDim, r.Dx()-2*pad)
	n := len(v.busy)
	if n == 0 {
		return
	}
	top := r.Min.Y + pad*2/3 + v.fm.Height + v.fs.Height*3/2
	cols := 2
	rows := (n + cols - 1) / cols
	gap := pad / 2
	cw := (r.Dx() - 2*pad - (cols-1)*gap) / cols
	ch := (r.Max.Y - pad - top - (rows-1)*gap) / rows
	for i, b := range v.busy {
		kind, idx := "P", i-2
		if n == 10 && i < 2 { // M1 Pro: cores 0-1 are the efficiency cluster
			kind, idx = "E", i
		} else if n != 10 {
			kind, idx = "cpu", i
		}
		x := r.Min.X + pad + (i%cols)*(cw+gap)
		y := top + (i/cols)*(ch+gap)
		cell := image.Rect(x, y, x+cw, y+ch)
		hot := mix(color.NRGBA{0x30, 0x60, 0xff, 0xff}, color.NRGBA{0xff, 0x50, 0x80, 0xff}, b)
		gpu.FillRoundRect(v.s, cell, float32(ch)/4, color.NRGBA{0x18, 0x20, 0x3a, 0xff})
		fill := cell
		fill.Max.X = cell.Min.X + max(int(float64(cell.Dx())*b), ch/2)
		gpu.FillRoundRect(v.s, fill, float32(ch)/4, withA(hot, uint8(0x60+0x9f*b)))
		label := fmt.Sprintf("%s%d", kind, idx)
		ty := y + (ch-v.fs.Height)/2
		v.text(v.fs, x+ch/3, ty, label, font.Bold, cText, 0)
		pct := fmt.Sprintf("%3.0f%%", 100*b)
		v.text(v.fs, cell.Max.X-ch/3-v.fs.Width(pct), ty, pct, font.Regular, cText, 0)
	}
}

// block draws one coprocessor: its edge and glow from the driver's state
// and how recently it logged, its lsdev lines, its newest log lines.
func (v *siliconView) block(c chipBlock, r image.Rectangle, d devSnap, ok bool, t float64, art func(image.Rectangle, devSnap, float64)) {
	edge := cAbsent
	state := "not in the device tree"
	if ok {
		edge = stateColor(d.state)
		state = d.name + " · " + string(d.state)
	}
	glow := 0.0
	if a, seen := v.active[d.name]; ok && seen {
		glow = math.Max(0, 1-v.now.Sub(a).Seconds()/0.8)
	}
	if ok && d.state == dev.Ready {
		glow = math.Max(glow, 0.15+0.1*math.Sin(t*2+float64(r.Min.X)))
	}
	v.panel(r, edge, glow)
	pad := v.fs.Height * 2 / 3
	x, y := r.Min.X+pad, r.Min.Y+pad/2
	w := r.Dx() - 2*pad
	tf := v.fm
	if art == nil {
		tf = v.fs
	}
	tx := v.text(tf, x, y, c.title, font.Bold, cText, 0)
	gpu.Circle(v.s, float32(tx+tf.Height/2), float32(y+tf.Height/2), float32(tf.Height)/5, edge)
	y += tf.Height
	if art != nil {
		v.text(v.fs, x, y, c.sub, font.Regular, cDim, w)
		y += v.fs.Height
	}
	v.text(v.fs, x, y, state, font.Regular, rgba(edge), w)
	if n := v.counts[d.name]; n > 0 {
		cnt := strconv.Itoa(n) + " lines"
		if n == 1 {
			cnt = "1 line"
		}
		v.text(v.fo, r.Max.X-pad-v.fo.Width(cnt), r.Min.Y+pad/2, cnt, font.Regular, cFaint, 0)
	}
	y += v.fs.Height
	if art != nil {
		ah := r.Dy() * 42 / 100
		art(image.Rect(x, y+pad/2, x+w, y+pad/2+ah), d, t)
		y += ah + pad + v.fo.Height*3/2 // the art's caption
	}
	lineH := v.fo.Height
	if d.err != nil {
		v.text(v.fo, x, y, d.err.Error(), font.Regular, rgba(cFail), w)
		y += lineH
	}
	for _, l := range d.lines {
		if y+lineH > r.Max.Y-pad {
			return
		}
		v.text(v.fo, x, y, strings.TrimSpace(l), font.Regular, cDim, w)
		y += lineH
	}
	logs := v.recent[d.name]
	if len(logs) == 0 || y+2*lineH > r.Max.Y-pad {
		return
	}
	y += lineH / 3
	room := (r.Max.Y - pad - y) / lineH
	if room < len(logs) {
		logs = logs[len(logs)-room:]
	}
	for i, l := range logs {
		c := cFaint
		if i == len(logs)-1 && glow > 0.3 {
			c = cText
		}
		v.text(v.fo, x, y, "› "+l, font.Regular, c, w)
		y += lineH
	}
}

// gpuArt: the 16 cores. Lit and rippling once the firmware is up; dim
// with a scan sweeping through them while it isn't.
func (v *siliconView) gpuArt(r image.Rectangle, d devSnap, t float64) {
	up := false
	for _, l := range d.lines {
		if strings.Contains(l, "firmware initialized") {
			up = true
		}
	}
	const cols, rows = 8, 2
	gap := max(2, r.Dy()/24)
	cw := (r.Dx() - (cols-1)*gap) / cols
	ch := (r.Dy() - (rows-1)*gap) / rows
	sweep := math.Mod(t*0.6, 1.4) - 0.2
	for i := range cols * rows {
		cx, cy := i%cols, i/cols
		cell := image.Rect(r.Min.X+cx*(cw+gap), r.Min.Y+cy*(ch+gap), r.Min.X+cx*(cw+gap)+cw, r.Min.Y+cy*(ch+gap)+ch)
		var c color.NRGBA
		if up {
			c = hueColor(0.75+0.15*math.Sin(t*1.5+float64(i)*0.4), uint8(0xa0+0x50*math.Sin(t*3+float64(i))))
		} else {
			f := math.Max(0, 1-math.Abs(float64(cx)/cols-sweep)*5)
			c = mix(color.NRGBA{0x1c, 0x24, 0x40, 0xff}, color.NRGBA{0xff, 0xb3, 0x3c, 0xff}, 0.12+0.5*f)
			if d.state != dev.Ready {
				c = color.NRGBA{0x1c, 0x24, 0x40, 0xff}
			}
		}
		gpu.FillRoundRect(v.s, cell, float32(min(cw, ch))/6, c)
		// each core's ALU grid, faintly
		for k := 1; k < 4; k++ {
			gpu.Blend(v.s, image.Rect(cell.Min.X+cw*k/4, cell.Min.Y+ch/6, cell.Min.X+cw*k/4+1, cell.Max.Y-ch/6), color.NRGBA{0, 0, 0, 0x40})
		}
	}
	msg := "firmware booting: RTKit up, waiting for its first 'initialized'"
	if up {
		msg = "firmware initialized: compute and render queues ready"
	} else if d.state != dev.Ready {
		msg = "driver not ready"
	}
	v.text(v.fo, r.Min.X, r.Max.Y+v.fo.Height/4, msg, font.Regular, cFaint, r.Dx())
}

// dcpArt: the panel DCP drives, to scale, notch and all, a scanline
// sweeping down what the boot framebuffer shows.
func (v *siliconView) dcpArt(r image.Rectangle, d devSnap, t float64) {
	const pw, ph, notchH, notchW = 3456, 2234, 74, 380
	sc := math.Min(float64(r.Dx())/pw, float64(r.Dy())/ph)
	w, h := int(pw*sc), int(ph*sc)
	p := image.Rect(r.Min.X+(r.Dx()-w)/2, r.Min.Y, r.Min.X+(r.Dx()-w)/2+w, r.Min.Y+h)
	gpu.FillRoundRect(v.s, p.Inset(-3), 8, color.NRGBA{0x50, 0x58, 0x70, 0xff})
	gpu.Gradient(v.s, p, color.NRGBA{0x10, 0x30, 0x60, 0xff}, color.NRGBA{0x30, 0x10, 0x40, 0xff}, true)
	// what godeep shows today: the boot framebuffer, below the notch rows
	nb := int(notchH * sc)
	gpu.Blend(v.s, image.Rect(p.Min.X, p.Min.Y, p.Max.X, p.Min.Y+nb), color.NRGBA{0, 0, 0, 0xd0})
	nw := int(notchW * sc)
	gpu.FillRoundRect(v.s, image.Rect(p.Min.X+(w-nw)/2, p.Min.Y, p.Min.X+(w+nw)/2, p.Min.Y+nb*2), float32(nb)/2, color.NRGBA{0, 0, 0, 0xff})
	if d.state == dev.Ready {
		sy := p.Min.Y + nb + int(math.Mod(t*0.5, 1)*float64(h-nb))
		gpu.Blend(v.s, image.Rect(p.Min.X, sy, p.Max.X, sy+max(1, h/80)), color.NRGBA{0x80, 0xd0, 0xff, 0x60})
	}
	v.text(v.fo, r.Min.X, p.Max.Y+v.fo.Height/4, "3456x2234 panel; the 74 rows beside the notch await IOMFB (endpoint 0x37)", font.Regular, cFaint, r.Dx())
}

// pulseAt is where a pulse is now: down its link, along the bus and up
// to the CPUs; false once it has arrived.
func (v *siliconView) pulseAt(pl pulse) (x, y float64, ok bool) {
	dst, ok := v.anchors["cpu"]
	if !ok {
		return 0, 0, false
	}
	const speed = 1.6 // screen heights a second
	dist := v.now.Sub(pl.start).Seconds() * speed * float64(v.m.Size.Y)
	leg1 := math.Abs(float64(v.m.BusY - pl.from.Y))
	leg2 := math.Abs(float64(dst.X - pl.from.X))
	leg3 := math.Abs(float64(dst.Y - v.m.BusY))
	switch {
	case dist < leg1:
		return float64(pl.from.X), float64(pl.from.Y) + math.Copysign(dist, float64(v.m.BusY-pl.from.Y)), true
	case dist < leg1+leg2:
		return float64(pl.from.X) + math.Copysign(dist-leg1, float64(dst.X-pl.from.X)), float64(v.m.BusY), true
	case dist < leg1+leg2+leg3:
		return float64(dst.X), float64(v.m.BusY) + math.Copysign(dist-leg1-leg2, float64(dst.Y-v.m.BusY)), true
	}
	return 0, 0, false
}

// drawPulses draws the pulses still on their way.
func (v *siliconView) drawPulses() {
	rad := float32(v.fs.Height) / 3
	for _, pl := range v.pulses {
		if x, y, ok := v.pulseAt(pl); ok {
			gpu.Circle(v.s, float32(x), float32(y), rad*2.5, withA(pl.c, 0x30))
			gpu.Circle(v.s, float32(x), float32(y), rad, pl.c)
		}
	}
}

func mix(a, b color.NRGBA, f float64) color.NRGBA {
	f = min(1, max(0, f))
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*f) }
	return color.NRGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), l(a.A, b.A)}
}

func hueColor(h float64, a uint8) color.NRGBA { return hsv(h, 0.65, 1, a) }
