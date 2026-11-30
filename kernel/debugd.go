package kernel

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

// DebugConfig controls native debug recording and real-time network streaming.
type DebugConfig struct {
	Enabled       bool          // start debugd automatically at boot
	Host          string        // optional dev-machine receiver "IP:5642"
	Label         string        // target volume name (default "GODEEPDATA")
	MaxBoots      int           // max boot-NNNN dirs to keep (default 5)
	MaxTextBytes  int           // rotate text.log at this size (default 4 MB)
	MaxPhotos     int           // photo ring size (default 100)
	MaxVideoBytes int           // per-segment MJPEG cap, 2 segments (default 64 MB)
	FrameEvery    time.Duration // video/frame capture interval (default 500ms = 2 fps)
	PhotoEvery    time.Duration // photo snapshot interval (default 5s)
	StackEvery    time.Duration // goroutine stack dump interval (default 30s)
}

func (c *DebugConfig) defaults() {
	if c.Label == "" {
		c.Label = "GODEEPDATA"
	}
	if c.MaxBoots <= 0 {
		c.MaxBoots = 5
	}
	if c.MaxTextBytes <= 0 {
		c.MaxTextBytes = 4 << 20
	}
	if c.MaxPhotos <= 0 {
		c.MaxPhotos = 100
	}
	if c.MaxVideoBytes <= 0 {
		c.MaxVideoBytes = 64 << 20
	}
	if c.FrameEvery <= 0 {
		c.FrameEvery = 500 * time.Millisecond
	}
	if c.PhotoEvery <= 0 {
		c.PhotoEvery = 5 * time.Second
	}
	if c.StackEvery <= 0 {
		c.StackEvery = 30 * time.Second
	}
}

// DebugRecorder manages rotated text/photo/video logging and optional
// real-time streaming to a dev machine.
type DebugRecorder struct {
	cfg DebugConfig
	mgr *dev.Manager
	fs  *vfs.NS
	log *klog.Log
	net cap.Net

	mu        sync.Mutex
	host      string
	bootDir   string
	textBuf   []byte
	photoIdx  int
	videoSeg  int
	videoSize int
	lastHash  uint64
	lastLog   int
	lastPhoto time.Time
	lastStack time.Time
	started   bool

	// Non-blocking outbound queues for network streaming.
	logCh   chan []byte
	frameCh chan []byte
	stackCh chan []byte
}

func newDebugRecorder(cfg DebugConfig, mgr *dev.Manager, fs *vfs.NS, log *klog.Log, netCap cap.Net) *DebugRecorder {
	cfg.defaults()
	return &DebugRecorder{
		cfg:     cfg,
		mgr:     mgr,
		fs:      fs,
		log:     log,
		net:     netCap,
		host:    cfg.Host,
		logCh:   make(chan []byte, 64),
		frameCh: make(chan []byte, 4),
		stackCh: make(chan []byte, 4),
	}
}

// SetHost updates the dev-machine receiver address ("IP:5642", or "" to disable).
func (d *DebugRecorder) SetHost(host string) {
	d.mu.Lock()
	d.host = strings.TrimSpace(host)
	d.mu.Unlock()
}

// Start spawns the debugd local recorder and debugnet non-blocking streamer.
func (d *DebugRecorder) Start(ctx context.Context, tab *proc.Table) {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return
	}
	d.started = true
	d.mu.Unlock()

	tab.Spawn(ctx, 0, proc.Spec{
		Name: "debugd",
		Main: func(pctx context.Context, _ *proc.Proc) error {
			return d.run(pctx)
		},
	})
	if d.net != nil {
		tab.Spawn(ctx, 0, proc.Spec{
			Name: "debugnet",
			Main: func(pctx context.Context, _ *proc.Proc) error {
				return d.runNet(pctx)
			},
		})
	}
}

func (d *DebugRecorder) run(ctx context.Context) error {
	tick := time.NewTicker(d.cfg.FrameEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			d.flushText(context.Background())
			return nil
		case now := <-tick.C:
			d.step(ctx, now)
		}
	}
}

func (d *DebugRecorder) step(ctx context.Context, now time.Time) {
	w := d.openWritable(ctx)

	// 1. Text logs (klog delta + periodic heartbeat).
	d.syncLogs(w)

	// 2. Stack dump every StackEvery.
	if now.Sub(d.lastStack) >= d.cfg.StackEvery {
		d.lastStack = now
		d.captureStacks(w)
	}

	// 3. Frame capture (pure-Go downscaled JPEG for MJPEG video + photo ring + live stream).
	jpegBytes, changed := d.captureFrame()
	if len(jpegBytes) > 0 && changed {
		// Fan out to network non-blockingly.
		select {
		case d.frameCh <- jpegBytes:
		default:
		}
		if w != nil {
			d.appendVideo(w, jpegBytes)
			if now.Sub(d.lastPhoto) >= d.cfg.PhotoEvery {
				d.lastPhoto = now
				d.savePhoto(w, jpegBytes)
			}
		}
	}
}

func (d *DebugRecorder) openWritable(ctx context.Context) vfs.Writable {
	if d.fs == nil {
		return nil
	}
	v, err := d.fs.Open(ctx, d.cfg.Label)
	if err != nil || !vfs.IsWritable(v) {
		return nil
	}
	w := v.(vfs.Writable)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bootDir == "" {
		d.bootDir = d.initBootDir(w)
	}
	return w
}

func (d *DebugRecorder) initBootDir(w vfs.Writable) string {
	_ = w.Mkdir("debug")
	ents, _ := fs.ReadDir(w, "debug")
	var boots []string
	maxNum := 0
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), "boot-") {
			boots = append(boots, e.Name())
			var n int
			if _, err := fmt.Sscanf(e.Name(), "boot-%d", &n); err == nil && n > maxNum {
				maxNum = n
			}
		}
	}
	sort.Strings(boots)
	// Prune oldest boot directories to stay within MaxBoots.
	for len(boots) >= d.cfg.MaxBoots {
		old := "debug/" + boots[0]
		removeDirSimple(w, old+"/photos")
		removeDirSimple(w, old)
		boots = boots[1:]
	}
	dir := fmt.Sprintf("debug/boot-%04d", maxNum+1)
	_ = w.Mkdir(dir)
	_ = w.Mkdir(dir + "/photos")
	return dir
}

func removeDirSimple(w vfs.Writable, dir string) {
	ents, err := fs.ReadDir(w, dir)
	if err == nil {
		for _, e := range ents {
			_ = w.Remove(dir + "/" + e.Name())
		}
	}
	_ = w.Remove(dir)
}

func (d *DebugRecorder) syncLogs(w vfs.Writable) {
	if d.log == nil {
		return
	}
	b := d.log.Bytes()
	total := len(b) + d.log.Dropped()
	if total == d.lastLog {
		return
	}
	delta := b
	if d.lastLog > 0 && total-d.lastLog < len(b) {
		delta = b[len(b)-(total-d.lastLog):]
	}
	d.lastLog = total

	cp := append([]byte(nil), delta...)
	select {
	case d.logCh <- cp:
	default:
	}

	if w == nil || d.bootDir == "" {
		return
	}
	d.textBuf = append(d.textBuf, delta...)
	if len(d.textBuf) >= d.cfg.MaxTextBytes {
		_ = w.Remove(d.bootDir + "/text.log.1")
		_ = w.Rename(d.bootDir+"/text.log", d.bootDir+"/text.log.1")
		d.textBuf = d.textBuf[:0]
	}
	_ = w.WriteFile(d.bootDir+"/text.log", d.textBuf)
}

func (d *DebugRecorder) flushText(ctx context.Context) {
	if w := d.openWritable(ctx); w != nil {
		d.syncLogs(w)
	}
}

func (d *DebugRecorder) captureStacks(w vfs.Writable) {
	buf := make([]byte, 64<<10)
	n := runtime.Stack(buf, true)
	snap := append([]byte(fmt.Sprintf("=== stacks @ %s (goroutines=%d) ===\n", time.Now().UTC().Format(time.RFC3339), runtime.NumGoroutine())), buf[:n]...)
	select {
	case d.stackCh <- snap:
	default:
	}
	if w != nil && d.bootDir != "" {
		_ = w.WriteFile(d.bootDir+"/stacks.log", snap)
	}
}

func (d *DebugRecorder) savePhoto(w vfs.Writable, jpegBytes []byte) {
	if d.bootDir == "" {
		return
	}
	name := fmt.Sprintf("%s/photos/%04d.jpg", d.bootDir, d.photoIdx%d.cfg.MaxPhotos)
	d.photoIdx++
	_ = w.WriteFile(name, jpegBytes)
}

func (d *DebugRecorder) appendVideo(w vfs.Writable, jpegBytes []byte) {
	if d.bootDir == "" {
		return
	}
	if d.videoSize+len(jpegBytes) > d.cfg.MaxVideoBytes {
		d.videoSeg = 1 - d.videoSeg
		d.videoSize = 0
		_ = w.Remove(fmt.Sprintf("%s/video-%d.mjpeg", d.bootDir, d.videoSeg))
	}
	path := fmt.Sprintf("%s/video-%d.mjpeg", d.bootDir, d.videoSeg)
	_, err := w.WriteAt(path, jpegBytes, int64(d.videoSize))
	if err != nil {
		// Create file on first write.
		if err := w.WriteFile(path, jpegBytes); err != nil {
			return
		}
	}
	d.videoSize += len(jpegBytes)
}

// captureFrame grabs the current framebuffer (if any display implements
// SnapshotPixels() ([]byte, int, image.Point)) and encodes a downscaled JPEG.
func (d *DebugRecorder) captureFrame() ([]byte, bool) {
	if d.mgr == nil {
		return nil, false
	}
	type snapDisp interface {
		gpu.Display
		SnapshotPixels() (pix []byte, stride int, size image.Point)
	}
	var pix []byte
	var stride int
	var size image.Point
	for _, s := range d.mgr.List() {
		if sd, ok := s.Service.(snapDisp); ok && s.State == dev.Ready {
			pix, stride, size = sd.SnapshotPixels()
			break
		}
	}
	if len(pix) == 0 || size.X <= 0 || size.Y <= 0 {
		return nil, false
	}

	// Quick FNV-1a change check (sampled every 16th pixel) to skip idle frames.
	h := fnv.New64a()
	step := max(1, len(pix)/4096)
	for i := 0; i < len(pix); i += step {
		h.Write(pix[i : i+1])
	}
	sum := h.Sum64()
	if sum == d.lastHash {
		return nil, false
	}
	d.lastHash = sum

	// Downscale to max 1280px wide with a 2x2 box filter so small terminal text
	// stays crisp on 4K displays.
	outW, outH := size.X, size.Y
	if outW > 1280 {
		outH = max(1, size.Y*1280/size.X)
		outW = 1280
	}
	img := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		sy0 := (y * size.Y) / outH
		sy1 := min(size.Y-1, sy0+1)
		srow0 := pix[sy0*stride:]
		srow1 := pix[sy1*stride:]
		for x := 0; x < outW; x++ {
			sx0 := (x * size.X) / outW
			sx1 := min(size.X-1, sx0+1)
			p00 := srow0[4*sx0 : 4*sx0+4]
			p10 := srow0[4*sx1 : 4*sx1+4]
			p01 := srow1[4*sx0 : 4*sx0+4]
			p11 := srow1[4*sx1 : 4*sx1+4]
			r := uint8((uint32(p00[2]) + uint32(p10[2]) + uint32(p01[2]) + uint32(p11[2])) >> 2)
			g := uint8((uint32(p00[1]) + uint32(p10[1]) + uint32(p01[1]) + uint32(p11[1])) >> 2)
			b := uint8((uint32(p00[0]) + uint32(p10[0]) + uint32(p01[0]) + uint32(p11[0])) >> 2)
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82}); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func (d *DebugRecorder) runNet(ctx context.Context) error {
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
				n, err := cap.Ready(dctx, d.net)
				if err != nil {
					return nil, err
				}
				return n.Dial(dctx, network, addr)
			},
		},
	}

	post := func(path, contentType string, body []byte) {
		d.mu.Lock()
		host := d.host
		d.mu.Unlock()
		if host == "" {
			return
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(rctx, http.MethodPost, "http://"+host+path, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", contentType)
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case b := <-d.logCh:
			post("/ingest/log", "text/plain; charset=utf-8", b)
		case b := <-d.frameCh:
			post("/ingest/frame", "image/jpeg", b)
		case b := <-d.stackCh:
			post("/ingest/stacks", "text/plain; charset=utf-8", b)
		}
	}
}
