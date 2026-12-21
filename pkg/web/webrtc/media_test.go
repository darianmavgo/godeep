package webrtc

import (
	"context"
	"image"
	"math"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/playback"
	"godeep/pkg/yuv"
)

func TestYUVToNRGBA(t *testing.T) {
	// 4x4 NV12 frame with stride > width (stride = 8).
	const (
		w, h   = 4, 4
		stride = 8
	)
	yPlane := make([]byte, stride*h)
	uvPlane := make([]byte, stride*(h/2))

	// Limited-range BT.709 white: Y=235, Cb=128, Cr=128 -> R=255, G=255, B=255.
	for row := range h {
		for col := range w {
			yPlane[row*stride+col] = 235
		}
	}
	for row := range h / 2 {
		for col := 0; col < w; col += 2 {
			uvPlane[row*stride+col] = 128
			uvPlane[row*stride+col+1] = 128
		}
	}
	im := &yuv.Image{
		Width:  w,
		Height: h,
		Depth:  8,
		Stride: stride,
		Y:      yPlane,
		CbCr:   uvPlane,
		Matrix: 1, // BT.709
	}

	got, err := YUVToNRGBA(im)
	if err != nil {
		t.Fatalf("YUVToNRGBA(white): %v", err)
	}
	if got.Bounds() != image.Rect(0, 0, w, h) {
		t.Fatalf("bounds = %v, want (0,0)-(4,4)", got.Bounds())
	}
	for y := range h {
		for x := range w {
			c := got.NRGBAAt(x, y)
			if c.R < 250 || c.G < 250 || c.B < 250 || c.A != 255 {
				t.Fatalf("white pixel (%d,%d) = %+v, want near (255,255,255,255)", x, y, c)
			}
		}
	}

	// Full-range BT.601 red: Y=76, Cb=85, Cr=255 -> R~255, G~0, B~0.
	// Verifies B/R channel swap from yuv.Table's BGRA to image.NRGBA's RGBA.
	for row := range h {
		for col := range w {
			yPlane[row*stride+col] = 76
		}
	}
	for row := range h / 2 {
		for col := 0; col < w; col += 2 {
			uvPlane[row*stride+col] = 85
			uvPlane[row*stride+col+1] = 255
		}
	}
	im.Full = true
	im.Matrix = 6 // BT.601
	red, err := YUVToNRGBA(im)
	if err != nil {
		t.Fatalf("YUVToNRGBA(red): %v", err)
	}
	c := red.NRGBAAt(1, 1)
	if c.R < 240 || c.G > 15 || c.B > 15 || c.A != 255 {
		t.Fatalf("red pixel = %+v, want near (255,0,0,255)", c)
	}

	// Error cases.
	if _, err := YUVToNRGBA(nil); err == nil {
		t.Fatal("expected error for nil image")
	}
	if _, err := YUVToNRGBA(&yuv.Image{Width: 0, Height: 4, Stride: 4}); err == nil {
		t.Fatal("expected error for zero width")
	}
	if _, err := YUVToNRGBA(&yuv.Image{Width: 4, Height: 4, Stride: 2, Y: yPlane, CbCr: uvPlane}); err == nil {
		t.Fatal("expected error for narrow stride")
	}
	if _, err := YUVToNRGBA(&yuv.Image{Width: 4, Height: 4, Stride: 4, Y: make([]byte, 4), CbCr: uvPlane}); err == nil {
		t.Fatal("expected error for short Y plane")
	}
	if _, err := YUVToNRGBA(&yuv.Image{Width: 4, Height: 4, Stride: 4, Y: yPlane, CbCr: make([]byte, 2)}); err == nil {
		t.Fatal("expected error for short CbCr plane")
	}
}

func TestMixToMonoAndResamplePCM(t *testing.T) {
	// 3-channel interleaved PCM matching drivers/apple/aop.Mic.
	interleaved := []float32{
		0.3, 0.6, 0.9, // avg = 0.6
		-0.3, 0.0, 0.3, // avg = 0.0
		1.0, 1.0, 1.0, // avg = 1.0
	}
	mono := MixToMono(interleaved, 3)
	if len(mono) != 3 {
		t.Fatalf("MixToMono len = %d, want 3", len(mono))
	}
	want := []float32{0.6, 0.0, 1.0}
	for i, w := range want {
		if math.Abs(float64(mono[i]-w)) > 1e-5 {
			t.Fatalf("mono[%d] = %v, want %v", i, mono[i], w)
		}
	}

	// Downsample 48 kHz -> 8 kHz (20 ms = 960 samples -> 160 samples).
	const (
		rate48k = 48000
		rate8k  = 8000
	)
	in48 := make([]float32, 960)
	for i := range in48 {
		in48[i] = float32(0.8 * math.Sin(2*math.Pi*440*float64(i)/rate48k))
	}
	down8 := ResamplePCM(in48, rate48k, rate8k)
	if len(down8) != 160 {
		t.Fatalf("downsample len = %d, want 160", len(down8))
	}
	// Upsample 8 kHz -> 48 kHz (160 samples -> 960 samples).
	up48 := ResamplePCM(down8, rate8k, rate48k)
	if len(up48) != 960 {
		t.Fatalf("upsample len = %d, want 960", len(up48))
	}
	// Verify the 440 Hz tone energy is preserved after 48k -> 8k -> 48k.
	var sumSq float64
	for _, s := range up48 {
		sumSq += float64(s) * float64(s)
	}
	rms := math.Sqrt(sumSq / float64(len(up48)))
	if rms < 0.45 || rms > 0.65 {
		t.Fatalf("resampled 440 Hz RMS = %v, want ~0.56", rms)
	}

	// Identity resample must return a distinct copy.
	same := ResamplePCM(mono, rate48k, rate48k)
	same[0] = -99
	if mono[0] == -99 {
		t.Fatal("identity ResamplePCM aliased input slice")
	}
}

func TestFloat32Int16AndPCMU(t *testing.T) {
	in := []float32{-1.5, -1.0, -0.5, 0, 0.5, 1.0, 1.5}
	i16 := Float32ToInt16(in)
	if i16[0] != -32767 || i16[1] != -32767 || i16[3] != 0 || i16[5] != 32767 || i16[6] != 32767 {
		t.Fatalf("Float32ToInt16 clamping = %v", i16)
	}
	back := Int16ToFloat32(i16)
	if math.Abs(float64(back[4]-0.5)) > 1e-3 {
		t.Fatalf("Int16ToFloat32 roundtrip[4] = %v, want ~0.5", back[4])
	}

	// G.711 u-law round-trip on silence and a 1 kHz sine wave at 8 kHz.
	pcm := make([]int16, 160)
	for i := range pcm {
		pcm[i] = int16(16000 * math.Sin(2*math.Pi*1000*float64(i)/8000))
	}
	ulaw := EncodePCMU(pcm)
	if len(ulaw) != len(pcm) {
		t.Fatalf("EncodePCMU len = %d, want %d", len(ulaw), len(pcm))
	}
	decoded := DecodePCMU(ulaw)
	if len(decoded) != len(pcm) {
		t.Fatalf("DecodePCMU len = %d, want %d", len(decoded), len(pcm))
	}
	// Silence (sample 0) should decode to 0.
	if decoded[0] != 0 {
		t.Fatalf("DecodePCMU(EncodePCMU(0)) = %d, want 0", decoded[0])
	}
	for i := range pcm {
		diff := math.Abs(float64(decoded[i]) - float64(pcm[i]))
		// G.711 u-law logarithmic quantization error is bounded by ~3.5% of amplitude + 64.
		limit := math.Abs(float64(pcm[i]))*0.05 + 64
		if diff > limit {
			t.Fatalf("u-law sample %d: in=%d decoded=%d diff=%.1f > %.1f", i, pcm[i], decoded[i], diff, limit)
		}
	}
}

func TestPCMChunker(t *testing.T) {
	// Accumulate 480-sample blocks (10 ms @ 48 kHz) into 960-sample frames (20 ms).
	ch := NewPCMChunker(960)
	var frames [][]float32
	emit := func(f []float32) bool {
		frames = append(frames, f)
		return true
	}

	b1 := make([]float32, 480)
	b2 := make([]float32, 480)
	b3 := make([]float32, 500)
	for i := range b1 {
		b1[i] = float32(i)
		b2[i] = float32(480 + i)
	}
	for i := range b3 {
		b3[i] = float32(960 + i)
	}

	if !ch.Push(b1, emit) {
		t.Fatal("Push b1 returned false")
	}
	if len(frames) != 0 || ch.Buffered() != 480 {
		t.Fatalf("after b1: frames=%d buffered=%d, want 0 and 480", len(frames), ch.Buffered())
	}
	if !ch.Push(b2, emit) {
		t.Fatal("Push b2 returned false")
	}
	if len(frames) != 1 || ch.Buffered() != 0 {
		t.Fatalf("after b2: frames=%d buffered=%d, want 1 and 0", len(frames), ch.Buffered())
	}
	if frames[0][0] != 0 || frames[0][959] != 959 {
		t.Fatalf("frame[0] endpoints = (%v, %v), want (0, 959)", frames[0][0], frames[0][959])
	}
	if !ch.Push(b3, emit) {
		t.Fatal("Push b3 returned false")
	}
	if ch.Buffered() != 500 {
		t.Fatalf("after b3: buffered=%d, want 500", ch.Buffered())
	}
	ch.Reset()
	if ch.Buffered() != 0 {
		t.Fatalf("after Reset: buffered=%d, want 0", ch.Buffered())
	}

	// Early stop when callback returns false.
	if ch.Push(make([]float32, 1920), func([]float32) bool { return false }) {
		t.Fatal("expected Push to return false when callback returns false")
	}
}

func TestAudioRing(t *testing.T) {
	ring := NewAudioRing(4)
	// Underflow while open yields silence with ok=true.
	l, r, ok := ring.Next()
	if !ok || l != 0 || r != 0 {
		t.Fatalf("open underflow = (%v, %v, %v), want (0, 0, true)", l, r, ok)
	}

	// Overflow drops oldest samples, keeping the 4 most recent.
	ring.Write([]float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6})
	if ring.Len() != 4 {
		t.Fatalf("ring.Len() = %d, want 4", ring.Len())
	}
	ring.Close()
	want := []float64{0.3, 0.4, 0.5, 0.6}
	for i, w := range want {
		l, r, ok := ring.Next()
		if !ok || math.Abs(l-w) > 1e-6 || l != r {
			t.Fatalf("sample %d = (%v, %v, %v), want (%v, %v, true)", i, l, r, ok, w, w)
		}
	}
	// Drained and closed yields ok=false.
	if _, _, ok := ring.Next(); ok {
		t.Fatal("expected ok=false after Close and drain")
	}
}

func TestMediaBridgeValidationAndCancellation(t *testing.T) {
	if _, err := NewMediaBridge(nil, MediaBridgeConfig{}); err == nil {
		t.Fatal("expected error when Config.Spawn is nil")
	}

	var wg sync.WaitGroup
	spawn := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(context.Background())
		}()
	}

	// Minimal valid 1x1 VP8 keyframe (RFC 6386 bitstream).
	vp8Keyframe1x1 := []byte{
		0x30, 0x01, 0x00, 0x9d, 0x01, 0x2a, 0x01, 0x00, 0x01, 0x00,
		0x02, 0x00, 0x34, 0x25, 0xa4, 0x00, 0x03, 0x70, 0x00, 0xfe,
		0xfb, 0x94, 0x00, 0x00,
	}
	videoSink := playback.NewVideoSink(nil)

	br, err := NewMediaBridge(nil, MediaBridgeConfig{
		Spawn:           spawn,
		RemoteVideoSink: videoSink,
	})
	if err != nil {
		t.Fatalf("NewMediaBridge: %v", err)
	}
	if err := br.Start(nil); err == nil {
		t.Fatal("expected error for Start(nil)")
	}

	ctx, cancel := context.WithCancel(context.Background())
	if err := br.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := br.Start(ctx); err == nil {
		t.Fatal("expected error on second Start")
	}

	// Deliver a VP8 keyframe directly into the remote video delivery path.
	br.deliverRemoteVideoFrame(ctx, "video/VP8", vp8Keyframe1x1, true)
	if videoSink.Frames() != 1 {
		t.Fatalf("videoSink.Frames() = %d, want 1", videoSink.Frames())
	}

	// Verify spawnWorker respects context cancellation promptly.
	started := make(chan struct{})
	exited := make(chan struct{})
	br.spawnWorker(func(wctx context.Context) {
		close(started)
		<-wctx.Done()
		close(exited)
	})
	<-started
	cancel()

	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not exit promptly on context cancellation")
	}
	br.Stop()
	wg.Wait()
}
