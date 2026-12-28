package sh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"godeep/drivers/apple/ave"
	"godeep/kernel/ipc"
	"godeep/kernel/proc"
	"github.com/darianmavgo/puremedia/mp4"
)

const (
	screenRecordFPS     = 15
	screenRecordQuality = 65
	screenRecordMaxW    = 1920
	screenRecordMaxH    = 1080
)

const demoUsage = `usage: demo [selftest | hw | all]
       demo record [selftest | hw | all] [FILE.mp4]
       screenrecord [-bitrate MBPS] [-hevc] [SECONDS [FILE.mp4]]`

func init() {
	builtins["demo"] = builtin{
		"demo [selftest | hw | all] | demo record [selftest | hw | all] [FILE.mp4]: run the feature selftest/showcase on demand, optionally recording the screen to an MP4",
		demoCmd,
	}
	builtins["screenrecord"] = builtin{
		"screenrecord [SECONDS [FILE.mp4]]: record the desktop screen to an H.264 MP4 in /Volumes/GODEEPDATA/Movies (^C stops)",
		screenRecordCmd,
	}
}

type demoOpts struct {
	mode   string // "selftest", "hw", "all"
	record bool
	file   string
}

func parseDemoArgs(args []string) (demoOpts, error) {
	opts := demoOpts{mode: "selftest"}
	modeSet := false
	for _, a := range args {
		switch strings.ToLower(strings.TrimSpace(a)) {
		case "record", "--record", "-r":
			opts.record = true
		case "selftest", "test":
			if modeSet {
				return opts, errors.New(demoUsage)
			}
			opts.mode = "selftest"
			modeSet = true
		case "hw", "hardware":
			if modeSet {
				return opts, errors.New(demoUsage)
			}
			opts.mode = "hw"
			modeSet = true
		case "all", "full":
			if modeSet {
				return opts, errors.New(demoUsage)
			}
			opts.mode = "all"
			modeSet = true
		case "run":
			// accepted alias for default
		default:
			if strings.HasSuffix(strings.ToLower(a), ".mp4") && opts.file == "" {
				opts.file = a
				opts.record = true
				continue
			}
			return opts, fmt.Errorf("demo: unknown argument %q\n%s", a, demoUsage)
		}
	}
	return opts, nil
}

func demoCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	opts, err := parseDemoArgs(args)
	if err != nil {
		return err
	}
	out := env.out()

	var logBuf bytes.Buffer
	runEnv := env
	if opts.record {
		runEnv.Out = io.MultiWriter(out, &logBuf)
	}

	var (
		recCancel context.CancelFunc
		recDone   chan screenRecordResult
		outPath   string
	)
	if opts.record {
		outPath = opts.file
		if outPath == "" {
			stamp := wallNow(env)().In(deskZone()).Format("2006-01-02-150405")
			outPath = fmt.Sprintf("%s/demo-%s-%s.mp4", moviesDir, opts.mode, stamp)
		}
		var recCtx context.Context
		recCtx, recCancel = context.WithCancel(ctx)
		defer recCancel()
		recDone = make(chan screenRecordResult, 1)
		if !p.Go(func(context.Context) {
			recDone <- recordScreenToMP4(recCtx, env, outPath)
		}) {
			recCancel()
			return errors.New("demo: process is ending")
		}
		fmt.Fprintf(out, "demo: recording screen to %s (mode: %s)...\n", outPath, opts.mode)
	}

	runErr := runDemoMode(ctx, runEnv, p, opts.mode)

	if opts.record {
		recCancel()
		res := <-recDone
		logPath := strings.TrimSuffix(outPath, path.Ext(outPath)) + ".log"
		if err := writeDemoFile(env, logPath, logBuf.Bytes()); err == nil {
			fmt.Fprintf(out, "demo: saved transcript to %s (%d bytes)\n", logPath, logBuf.Len())
		}
		if res.err != nil {
			fmt.Fprintf(out, "demo: video recording unavailable (%v)\n", res.err)
		} else {
			fmt.Fprintf(out, "demo: saved video to %s (%dx%d, %d frames, %v, %s) — play %s\n",
				res.path, res.width, res.height, res.frames, res.duration.Round(100*time.Millisecond), size(int64(res.bytes)), res.path)
		}
	}
	return runErr
}

func runDemoMode(ctx context.Context, env Env, p *proc.Proc, mode string) error {
	switch mode {
	case "selftest":
		return selftestCmd(ctx, env, p, nil)
	case "hw":
		return hwCmd(ctx, env, p, []string{"demo", "all"})
	case "all":
		err1 := selftestCmd(ctx, env, p, nil)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err2 := hwCmd(ctx, env, p, []string{"demo", "all"})
		return errors.Join(err1, err2)
	default:
		return errors.New(demoUsage)
	}
}

func screenRecordCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var (
		limit   time.Duration
		outPath string
		bitrate int
		hevc    bool
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-hevc":
			hevc = true
			continue
		case "-bitrate":
			if i+1 >= len(args) {
				return errors.New(demoUsage)
			}
			i++
			mbps, err := strconv.ParseFloat(args[i], 64)
			if err != nil || mbps <= 0 || mbps > 200 {
				return fmt.Errorf("screenrecord: bad bitrate %q (Mbps)", args[i])
			}
			bitrate = int(mbps * 1_000_000)
			continue
		}
		if strings.HasSuffix(strings.ToLower(a), ".mp4") && outPath == "" {
			outPath = a
			continue
		}
		secs, err := strconv.ParseFloat(strings.TrimSuffix(a, "s"), 64)
		if err != nil || secs <= 0 || secs > longestRecord.Seconds() {
			return fmt.Errorf("screenrecord: bad duration %q (0.5 to %.0f seconds)", a, longestRecord.Seconds())
		}
		limit = time.Duration(secs * float64(time.Second))
	}
	if outPath == "" {
		stamp := wallNow(env)().In(deskZone()).Format("2006-01-02-150405")
		outPath = fmt.Sprintf("%s/screen-%s.mp4", moviesDir, stamp)
	}
	recCtx := ctx
	var cancel context.CancelFunc
	if limit > 0 {
		recCtx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
		fmt.Fprintf(env.out(), "screenrecord: recording %v to %s (^C to stop early)...\n", limit.Round(100*time.Millisecond), outPath)
	} else {
		fmt.Fprintf(env.out(), "screenrecord: recording to %s (^C to stop)...\n", outPath)
	}
	res := recordScreenToMP4Opts(recCtx, env, outPath, bitrate, hevc)
	if res.err != nil {
		return res.err
	}
	fmt.Fprintf(env.out(), "screenrecord: saved %s (%dx%d, %d frames, %v, %s) — play %s\n",
		res.path, res.width, res.height, res.frames, res.duration.Round(100*time.Millisecond), size(int64(res.bytes)), res.path)
	return nil
}

type screenRecordResult struct {
	path     string
	width    int
	height   int
	frames   int
	bytes    int
	duration time.Duration
	err      error
}

func recordScreenToMP4(ctx context.Context, env Env, outPath string) screenRecordResult {
	return recordScreenToMP4Opts(ctx, env, outPath, 0, false)
}

func recordScreenToMP4Opts(ctx context.Context, env Env, outPath string, bitrate int, hevc bool) screenRecordResult {
	port, err := ipc.Lookup[LookReq, []byte](env.Ports, LookPort)
	if err != nil {
		return screenRecordResult{err: fmt.Errorf("desktop not running (%w)", err)}
	}
	enc, ok := find[filmEncoder](env)
	if !ok {
		return screenRecordResult{err: errors.New("no hardware H.264 encoder (ave0)")}
	}

	var (
		video  *ave.Video
		writer *mp4.Writer
		encW   int
		encH   int
		frames int
		start  time.Time
		lastAt time.Duration
	)
	defer func() {
		if video != nil {
			video.Close()
		}
	}()

	interval := time.Second / screenRecordFPS
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	captureOne := func() error {
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		raw, err := port.Call(callCtx, LookReq{Op: "nv12"})
		cancel()
		if err != nil {
			return err
		}
		if len(raw) < 8 {
			return errors.New("short nv12 frame")
		}
		w := int(binary.LittleEndian.Uint32(raw[0:4]))
		h := int(binary.LittleEndian.Uint32(raw[4:8]))
		yLen := w * h
		uvLen := w * (h / 2)
		if w <= 0 || h <= 0 || len(raw) < 8+yLen+uvLen {
			return errors.New("invalid nv12 frame size")
		}
		if video == nil {
			encW, encH = w, h
			if hevc {
				writer = mp4.NewHEVCWriter(encW, encH)
			} else {
				writer = mp4.NewWriter(encW, encH)
			}
			codec, prof := ave.CodecH264, ave.High
			if hevc {
				codec, prof = ave.CodecHEVC, ave.ProfileHEVCMain
			}
			video, err = enc.Open(ctx, ave.Params{
				Codec:   codec,
				Width:   encW,
				Height:  encH,
				FPSNum:  screenRecordFPS,
				FPSDen:  1,
				GOP:     screenRecordFPS,
				Quality: screenRecordQuality,
				Profile: prof,
				BitRate: bitrate,
				Thrifty: true,
			})
			if err != nil {
				return err
			}
			start = time.Now()
		}
		if w != encW || h != encH {
			return nil // skip transient size mismatch
		}
		y := raw[8 : 8+yLen]
		uv := raw[8+yLen : 8+yLen+uvLen]
		var at time.Duration
		if frames == 0 {
			start = time.Now()
			at = 0
		} else {
			at = time.Since(start)
			if at <= lastAt {
				at = lastAt + time.Millisecond
			}
		}
		b, err := video.Encode(ctx, &ave.Picture{Y: y, CbCr: uv, YStride: encW, CStride: encW})
		if err != nil {
			return err
		}
		if err := writer.Picture(b, at); err != nil {
			return err
		}
		lastAt = at
		frames++
		return nil
	}

	// Capture an initial frame immediately before waiting for the first tick.
	if err := captureOne(); err != nil && ctx.Err() == nil {
		return screenRecordResult{err: err}
	}

loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-ticker.C:
			if time.Since(start) >= longestRecord {
				break loop
			}
			if err := captureOne(); err != nil {
				if ctx.Err() != nil {
					break loop
				}
				return screenRecordResult{err: err}
			}
		}
	}

	if writer == nil || frames == 0 {
		return screenRecordResult{err: errors.New("no frames captured")}
	}
	var buf bytes.Buffer
	if _, err := writer.WriteTo(&buf); err != nil {
		return screenRecordResult{err: err}
	}
	if err := writeDemoFile(env, outPath, buf.Bytes()); err != nil {
		return screenRecordResult{err: err}
	}
	return screenRecordResult{
		path:     outPath,
		width:    encW,
		height:   encH,
		frames:   frames,
		bytes:    buf.Len(),
		duration: writer.Duration(),
	}
}

func writeDemoFile(env Env, dst string, data []byte) error {
	w, rel, err := writable(context.Background(), env, dst)
	if err != nil {
		return err
	}
	if dir := path.Dir(rel); dir != "" && dir != "." {
		_ = w.Mkdir(dir)
	}
	return w.WriteFile(rel, data)
}

// screenRecordSize computes the AVE-compatible NV12 dimensions for srcW x srcH:
// fits within 1920x1080, width is a multiple of 64 (>= 64), height is even (>= 2).
// For the MacBook Pro 16" Retina display (3456x2160), this yields 1728x1080 (exact 2:1).
func screenRecordSize(srcW, srcH int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 64, 2
	}
	w, h := srcW, srcH
	if w > screenRecordMaxW || h > screenRecordMaxH {
		// Fit proportionally within screenRecordMaxW x screenRecordMaxH.
		if w*screenRecordMaxH >= h*screenRecordMaxW {
			h = h * screenRecordMaxW / w
			w = screenRecordMaxW
		} else {
			w = w * screenRecordMaxH / h
			h = screenRecordMaxH
		}
	}
	w = w &^ 63
	if w < 64 {
		w = 64
	}
	h = h &^ 1
	if h < 2 {
		h = 2
	}
	return w, h
}

// encodeNV12Frame downsamples img to AVE-aligned BT.709 NV12 and prefixes it
// with 8 bytes of little-endian (width, height).
func encodeNV12Frame(img *image.RGBA) []byte {
	srcW := img.Rect.Dx()
	srcH := img.Rect.Dy()
	dstW, dstH := screenRecordSize(srcW, srcH)
	ySize := dstW * dstH
	uvSize := dstW * (dstH / 2)
	out := make([]byte, 8+ySize+uvSize)
	binary.LittleEndian.PutUint32(out[0:4], uint32(dstW))
	binary.LittleEndian.PutUint32(out[4:8], uint32(dstH))
	yPlane := out[8 : 8+ySize]
	uvPlane := out[8+ySize:]

	pix := img.Pix
	stride := img.Stride
	for dy := 0; dy < dstH; dy++ {
		sy := dy * srcH / dstH
		rowOff := sy * stride
		yRow := yPlane[dy*dstW:]
		for dx := 0; dx < dstW; dx++ {
			sx := dx * srcW / dstW
			off := rowOff + sx*4
			r := int32(pix[off])
			g := int32(pix[off+1])
			b := int32(pix[off+2])
			// BT.709 limited-range Y: 16 + (47*R + 157*G + 16*B + 128) >> 8
			yVal := 16 + ((47*r + 157*g + 16*b + 128) >> 8)
			if yVal < 16 {
				yVal = 16
			} else if yVal > 235 {
				yVal = 235
			}
			yRow[dx] = byte(yVal)
		}
	}

	for dy := 0; dy < dstH; dy += 2 {
		sy := dy * srcH / dstH
		rowOff := sy * stride
		uvRow := uvPlane[(dy/2)*dstW:]
		for dx := 0; dx < dstW; dx += 2 {
			sx := dx * srcW / dstW
			off := rowOff + sx*4
			r := int32(pix[off])
			g := int32(pix[off+1])
			b := int32(pix[off+2])
			// BT.709 limited-range Cb, Cr
			cb := 128 + ((-26*r - 87*g + 112*b + 128) >> 8)
			cr := 128 + ((112*r - 102*g - 10*b + 128) >> 8)
			if cb < 16 {
				cb = 16
			} else if cb > 240 {
				cb = 240
			}
			if cr < 16 {
				cr = 16
			} else if cr > 240 {
				cr = 240
			}
			uvRow[dx] = byte(cb)
			uvRow[dx+1] = byte(cr)
		}
	}
	return out
}
