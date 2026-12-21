package webrtc

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtp/codecs"
	pion "github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"godeep/pkg/web/playback"
	"godeep/pkg/yuv"
)

// CameraSource streams live NV12/YUV camera frames until f returns false,
// ctx is cancelled, or the hardware fails.
// Callers adapt drivers/apple/isp.Camera.Stream to *yuv.Image.
type CameraSource interface {
	Stream(ctx context.Context, f func(*yuv.Image) bool) error
}

// MicSource captures interleaved float32 PCM samples from a microphone.
// drivers/apple/aop.Mic directly satisfies this interface.
type MicSource interface {
	Format() (channels, rate int)
	Record(ctx context.Context, f func([]float32) bool) error
}

// AudioSink plays 48 kHz stereo float64 PCM frames to speakers or headphones.
// drivers/apple/macaudio.Card directly satisfies this interface.
type AudioSink interface {
	Play(ctx context.Context, next func() (left, right float64, ok bool)) error
}

// VideoSink receives decoded NRGBA frames or raw VP8 keyframes for display.
// *playback.VideoSink directly satisfies this interface.
type VideoSink interface {
	PushImage(img *image.NRGBA)
	PushVP8(frame []byte) error
}

var _ VideoSink = (*playback.VideoSink)(nil)

const (
	defaultVideoFPS         = 30
	defaultAudioFrameDur    = 20 * time.Millisecond
	defaultOutputSampleRate = 48000
	defaultPCMURate         = 8000
	remoteReadPoll          = 50 * time.Millisecond
	maxVP8FrameBytes        = 4 << 20
)

// MediaBridgeConfig configures hardware media sources, sinks, codecs, and
// supervised goroutine spawning for a MediaBridge.
type MediaBridgeConfig struct {
	// Spawn launches a supervised goroutine (for example, wrapping proc.Proc.Go).
	// Required: MediaBridge never uses bare goroutines.
	Spawn func(func(context.Context))

	// Local outbound hardware sources (nil disables that direction).
	Camera CameraSource
	Mic    MicSource

	// Local preview and remote inbound sinks (nil disables that sink).
	LocalVideoSink  VideoSink
	RemoteVideoSink VideoSink
	AudioSink       AudioSink
	AudioMixer      *playback.AudioMixer

	// VideoMIME sets the outbound video track codec (defaults to pion.MimeTypeVP8).
	VideoMIME string
	// EncodeVideo encodes a live camera *yuv.Image into a compressed frame payload
	// (for example, H.264 via drivers/apple/ave or VP8). If nil, camera frames still
	// feed LocalVideoSink without writing RTP video samples.
	EncodeVideo func(ctx context.Context, frame *yuv.Image) ([]byte, error)
	// DecodeVideo decodes a reassembled remote video frame into *image.NRGBA
	// (for example, H.264 via drivers/apple/avd). If nil, VP8 keyframes are pushed
	// directly to RemoteVideoSink.PushVP8.
	DecodeVideo func(ctx context.Context, mimeType string, frame []byte) (*image.NRGBA, error)

	// AudioMIME sets the outbound audio track codec (defaults to pion.MimeTypePCMU).
	AudioMIME string
	// AudioRate sets the outbound codec sample rate in Hz
	// (defaults to 8000 for PCMU, 48000 otherwise).
	AudioRate int
	// AudioFrameDuration sets the audio packetization interval (defaults to 20ms).
	AudioFrameDuration time.Duration
	// EncodeAudio encodes one mono float32 frame at AudioRate into a codec payload.
	// If nil and AudioMIME is PCMU, built-in pure-Go G.711 u-law encoding is used.
	EncodeAudio func(pcm []float32) ([]byte, error)
	// DecodeAudio decodes one remote RTP audio payload into mono float32 PCM and
	// its sample rate. If nil and the remote track is PCMU, built-in G.711 u-law
	// decoding at 8000 Hz is used.
	DecodeAudio func(mimeType string, payload []byte) (pcm []float32, sampleRate int, err error)

	// OutputSampleRate is the AudioSink playback sample rate in Hz (defaults to 48000).
	OutputSampleRate int
	// VideoFPS is the nominal frame rate used for RTP sample durations (defaults to 30).
	VideoFPS int
	// OnError receives non-cancellation errors from background media pumps.
	OnError func(error)
}

// MediaBridge connects GoDeep hardware media sources and sinks to a WebRTC
// PeerConnection. All background workers are launched through Config.Spawn and
// exit promptly on context cancellation or Stop.
type MediaBridge struct {
	pc         *pion.PeerConnection
	cfg        MediaBridgeConfig
	videoTrack *pion.TrackLocalStaticSample
	audioTrack *pion.TrackLocalStaticSample
	audioRing  *AudioRing

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	started bool
	stopped bool
	wg      sync.WaitGroup
}

// NewMediaBridge constructs a MediaBridge for pc and registers local video and
// audio tracks when Camera or Mic sources are configured.
func NewMediaBridge(pc *pion.PeerConnection, cfg MediaBridgeConfig) (*MediaBridge, error) {
	if cfg.Spawn == nil {
		return nil, errors.New("webrtc: MediaBridge requires Config.Spawn")
	}
	if cfg.VideoMIME == "" {
		cfg.VideoMIME = pion.MimeTypeVP8
	}
	if cfg.AudioMIME == "" {
		cfg.AudioMIME = pion.MimeTypePCMU
	}
	if cfg.AudioRate <= 0 {
		if strings.EqualFold(cfg.AudioMIME, pion.MimeTypePCMU) {
			cfg.AudioRate = defaultPCMURate
		} else {
			cfg.AudioRate = defaultOutputSampleRate
		}
	}
	if cfg.AudioFrameDuration <= 0 {
		cfg.AudioFrameDuration = defaultAudioFrameDur
	}
	if cfg.OutputSampleRate <= 0 {
		cfg.OutputSampleRate = defaultOutputSampleRate
	}
	if cfg.VideoFPS <= 0 {
		cfg.VideoFPS = defaultVideoFPS
	}

	b := &MediaBridge{
		pc:  pc,
		cfg: cfg,
	}
	if cfg.AudioSink != nil {
		// 200 ms jitter buffer at output sample rate.
		b.audioRing = NewAudioRing(cfg.OutputSampleRate / 5)
	}

	if pc != nil {
		if cfg.Camera != nil {
			tr, err := pion.NewTrackLocalStaticSample(
				pion.RTPCodecCapability{MimeType: cfg.VideoMIME},
				"camera-video",
				"godeep-media",
			)
			if err != nil {
				return nil, fmt.Errorf("webrtc: new local video track: %w", err)
			}
			if _, err := pc.AddTrack(tr); err != nil {
				return nil, fmt.Errorf("webrtc: add local video track: %w", err)
			}
			b.videoTrack = tr
		}
		if cfg.Mic != nil {
			tr, err := pion.NewTrackLocalStaticSample(
				pion.RTPCodecCapability{MimeType: cfg.AudioMIME},
				"mic-audio",
				"godeep-media",
			)
			if err != nil {
				return nil, fmt.Errorf("webrtc: new local audio track: %w", err)
			}
			if _, err := pc.AddTrack(tr); err != nil {
				return nil, fmt.Errorf("webrtc: add local audio track: %w", err)
			}
			b.audioTrack = tr
		}
	}

	return b, nil
}

// BindMedia attaches a MediaBridge to peer pcID on Manager m, wiring incoming
// remote tracks to the bridge automatically.
func (m *Manager) BindMedia(pcID int, cfg MediaBridgeConfig) (*MediaBridge, error) {
	pc, err := m.getPeer(pcID)
	if err != nil {
		return nil, err
	}
	br, err := NewMediaBridge(pc, cfg)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	ent := m.peers[pcID]
	if ent == nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("webrtc: unknown peer %d", pcID)
	}
	prev := ent.bridge
	ent.bridge = br
	m.mu.Unlock()
	if prev != nil {
		prev.Stop()
	}
	return br, nil
}

// VideoTrack returns the local video sample track created for Camera, or nil.
func (b *MediaBridge) VideoTrack() *pion.TrackLocalStaticSample { return b.videoTrack }

// AudioTrack returns the local audio sample track created for Mic, or nil.
func (b *MediaBridge) AudioTrack() *pion.TrackLocalStaticSample { return b.audioTrack }

// Start launches the configured camera, microphone, and speaker pumps under ctx
// using Config.Spawn.
func (b *MediaBridge) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("webrtc: nil context")
	}
	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return errors.New("webrtc: MediaBridge already started")
	}
	if b.stopped {
		b.mu.Unlock()
		return errors.New("webrtc: MediaBridge already stopped")
	}
	b.ctx, b.cancel = context.WithCancel(ctx)
	b.started = true
	b.mu.Unlock()

	if b.cfg.Camera != nil {
		b.spawnWorker(b.pumpCamera)
	}
	if b.cfg.Mic != nil {
		b.spawnWorker(b.pumpMic)
	}
	if b.cfg.AudioSink != nil {
		b.spawnWorker(b.pumpAudioSink)
	}
	return nil
}

// Stop cancels all media pumps, closes the audio playback ring, and waits for
// all spawned workers to exit.
func (b *MediaBridge) Stop() {
	b.mu.Lock()
	b.stopped = true
	cancel := b.cancel
	ring := b.audioRing
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ring != nil {
		ring.Close()
	}
	b.wg.Wait()
}

// Wait blocks until all workers spawned by the bridge have exited.
func (b *MediaBridge) Wait() {
	b.wg.Wait()
}

func (b *MediaBridge) spawnWorker(fn func(context.Context)) {
	b.mu.Lock()
	if b.stopped || b.ctx == nil {
		b.mu.Unlock()
		return
	}
	runCtx := b.ctx
	b.wg.Add(1)
	b.mu.Unlock()

	b.cfg.Spawn(func(spawnCtx context.Context) {
		defer b.wg.Done()
		workerCtx := runCtx
		if spawnCtx != nil && spawnCtx != runCtx {
			var cancel context.CancelFunc
			workerCtx, cancel = context.WithCancel(runCtx)
			defer cancel()
			// Propagate spawnCtx cancellation into workerCtx if spawnCtx cancels first.
			stop := context.AfterFunc(spawnCtx, cancel)
			defer stop()
		}
		fn(workerCtx)
	})
}

func (b *MediaBridge) reportErr(ctx context.Context, err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if ctx.Err() != nil {
		return
	}
	if b.cfg.OnError != nil {
		b.cfg.OnError(err)
	}
}

func (b *MediaBridge) pumpCamera(ctx context.Context) {
	nominalDur := time.Second / time.Duration(b.cfg.VideoFPS)
	var lastAt time.Duration
	var hasLast bool

	err := b.cfg.Camera.Stream(ctx, func(im *yuv.Image) bool {
		if ctx.Err() != nil {
			return false
		}
		if im == nil {
			return true
		}
		if b.cfg.LocalVideoSink != nil {
			if nrgba, err := YUVToNRGBA(im); err == nil {
				b.cfg.LocalVideoSink.PushImage(nrgba)
			}
		}
		if b.videoTrack != nil && b.cfg.EncodeVideo != nil {
			payload, err := b.cfg.EncodeVideo(ctx, im)
			if err != nil {
				b.reportErr(ctx, err)
				return ctx.Err() == nil
			}
			if len(payload) > 0 {
				dur := nominalDur
				if hasLast && im.At > lastAt {
					d := im.At - lastAt
					if d > 0 && d < time.Second {
						dur = d
					}
				}
				lastAt = im.At
				hasLast = true
				if err := b.videoTrack.WriteSample(media.Sample{
					Data:     payload,
					Duration: dur,
				}); err != nil {
					b.reportErr(ctx, err)
					return ctx.Err() == nil
				}
			}
		}
		return ctx.Err() == nil
	})
	b.reportErr(ctx, err)
}

func (b *MediaBridge) pumpMic(ctx context.Context) {
	ch, rate := b.cfg.Mic.Format()
	if ch < 1 {
		ch = 1
	}
	if rate <= 0 {
		rate = defaultOutputSampleRate
	}
	targetRate := b.cfg.AudioRate
	frameSamples := int(time.Duration(targetRate) * b.cfg.AudioFrameDuration / time.Second)
	if frameSamples < 1 {
		frameSamples = 160
	}
	chunker := NewPCMChunker(frameSamples)

	encode := b.cfg.EncodeAudio
	if encode == nil && strings.EqualFold(b.cfg.AudioMIME, pion.MimeTypePCMU) {
		encode = func(pcm []float32) ([]byte, error) {
			return EncodePCMU(Float32ToInt16(pcm)), nil
		}
	}

	err := b.cfg.Mic.Record(ctx, func(interleaved []float32) bool {
		if ctx.Err() != nil {
			return false
		}
		if b.audioTrack == nil || encode == nil || len(interleaved) == 0 {
			return true
		}
		mono := MixToMono(interleaved, ch)
		resampled := ResamplePCM(mono, rate, targetRate)
		return chunker.Push(resampled, func(frame []float32) bool {
			if ctx.Err() != nil {
				return false
			}
			payload, err := encode(frame)
			if err != nil {
				b.reportErr(ctx, err)
				return ctx.Err() == nil
			}
			if len(payload) == 0 {
				return true
			}
			if err := b.audioTrack.WriteSample(media.Sample{
				Data:     payload,
				Duration: b.cfg.AudioFrameDuration,
			}); err != nil {
				b.reportErr(ctx, err)
				return ctx.Err() == nil
			}
			return true
		})
	})
	b.reportErr(ctx, err)
}

func (b *MediaBridge) pumpAudioSink(ctx context.Context) {
	defer b.audioRing.Close()
	err := b.cfg.AudioSink.Play(ctx, func() (float64, float64, bool) {
		if ctx.Err() != nil {
			return 0, 0, false
		}
		return b.audioRing.Next()
	})
	b.reportErr(ctx, err)
}

// HandleRemoteTrack spawns a supervised worker to read RTP packets from tr and
// route decoded video frames to RemoteVideoSink and audio PCM to AudioSink /
// AudioMixer.
func (b *MediaBridge) HandleRemoteTrack(tr *pion.TrackRemote) {
	if tr == nil {
		return
	}
	b.spawnWorker(func(ctx context.Context) {
		switch tr.Kind() {
		case pion.RTPCodecTypeVideo:
			b.readRemoteVideo(ctx, tr)
		case pion.RTPCodecTypeAudio:
			b.readRemoteAudio(ctx, tr)
		}
	})
}

func (b *MediaBridge) readRemoteVideo(ctx context.Context, tr *pion.TrackRemote) {
	if b.cfg.RemoteVideoSink == nil {
		return
	}
	mime := tr.Codec().MimeType
	isVP8 := strings.EqualFold(mime, pion.MimeTypeVP8)
	var frameBuf []byte
	var inFrame bool

	for {
		if ctx.Err() != nil {
			return
		}
		_ = tr.SetReadDeadline(time.Now().Add(remoteReadPoll))
		pkt, _, err := tr.ReadRTP()
		if err != nil {
			if isTimeoutErr(err) {
				continue
			}
			if !errors.Is(err, io.EOF) {
				b.reportErr(ctx, err)
			}
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}

		if isVP8 {
			var vp8Pkt codecs.VP8Packet
			payload, err := vp8Pkt.Unmarshal(pkt.Payload)
			if err != nil || len(payload) == 0 {
				continue
			}
			if vp8Pkt.S == 1 && vp8Pkt.PID == 0 {
				frameBuf = append(frameBuf[:0], payload...)
				inFrame = true
			} else if inFrame {
				if len(frameBuf)+len(payload) > maxVP8FrameBytes {
					frameBuf = frameBuf[:0]
					inFrame = false
					continue
				}
				frameBuf = append(frameBuf, payload...)
			}
			if inFrame && pkt.Marker {
				complete := append([]byte(nil), frameBuf...)
				frameBuf = frameBuf[:0]
				inFrame = false
				b.deliverRemoteVideoFrame(ctx, mime, complete, true)
			}
			continue
		}

		b.deliverRemoteVideoFrame(ctx, mime, pkt.Payload, false)
	}
}

func (b *MediaBridge) deliverRemoteVideoFrame(ctx context.Context, mime string, frame []byte, isVP8 bool) {
	if len(frame) == 0 || b.cfg.RemoteVideoSink == nil {
		return
	}
	if b.cfg.DecodeVideo != nil {
		img, err := b.cfg.DecodeVideo(ctx, mime, frame)
		if err != nil {
			b.reportErr(ctx, err)
			return
		}
		if img != nil {
			b.cfg.RemoteVideoSink.PushImage(img)
		}
		return
	}
	// Built-in pure-Go VP8 decoder handles keyframes (RFC 6386 bit 0 == 0).
	if isVP8 && frame[0]&1 == 0 {
		if err := b.cfg.RemoteVideoSink.PushVP8(frame); err != nil {
			b.reportErr(ctx, err)
		}
	}
}

func (b *MediaBridge) readRemoteAudio(ctx context.Context, tr *pion.TrackRemote) {
	if b.cfg.AudioSink == nil && b.cfg.AudioMixer == nil {
		return
	}
	mime := tr.Codec().MimeType
	isPCMU := strings.EqualFold(mime, pion.MimeTypePCMU)

	for {
		if ctx.Err() != nil {
			return
		}
		_ = tr.SetReadDeadline(time.Now().Add(remoteReadPoll))
		pkt, _, err := tr.ReadRTP()
		if err != nil {
			if isTimeoutErr(err) {
				continue
			}
			if !errors.Is(err, io.EOF) {
				b.reportErr(ctx, err)
			}
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}

		var pcm []float32
		var rate int
		if b.cfg.DecodeAudio != nil {
			pcm, rate, err = b.cfg.DecodeAudio(mime, pkt.Payload)
			if err != nil {
				b.reportErr(ctx, err)
				continue
			}
		} else if isPCMU {
			pcm = Int16ToFloat32(DecodePCMU(pkt.Payload))
			rate = defaultPCMURate
		} else {
			continue
		}
		if len(pcm) == 0 {
			continue
		}
		if rate <= 0 {
			rate = b.cfg.OutputSampleRate
		}
		out := ResamplePCM(pcm, rate, b.cfg.OutputSampleRate)
		if b.cfg.AudioMixer != nil {
			b.cfg.AudioMixer.PushPCM(out, 1.0)
		}
		if b.audioRing != nil {
			b.audioRing.Write(out)
		}
	}
}

func isTimeoutErr(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// --- Pure-logic video & audio conversion helpers -----------------------------

// YUVToNRGBA converts an NV12 (8-bit) or P010 (10-bit) *yuv.Image into an
// *image.NRGBA suitable for playback.VideoSink or <video> rendering.
func YUVToNRGBA(im *yuv.Image) (*image.NRGBA, error) {
	if im == nil {
		return nil, errors.New("webrtc: nil yuv image")
	}
	if im.Width < 1 || im.Height < 1 || im.Width > 8192 || im.Height > 8192 {
		return nil, fmt.Errorf("webrtc: invalid yuv dimensions %dx%d", im.Width, im.Height)
	}
	bps := 1
	if im.Depth > 8 {
		bps = 2
	}
	minStride := im.Width * bps
	if im.Stride < minStride {
		return nil, fmt.Errorf("webrtc: yuv stride %d smaller than row width %d", im.Stride, minStride)
	}
	yNeed := (im.Height-1)*im.Stride + minStride
	if len(im.Y) < yNeed {
		return nil, fmt.Errorf("webrtc: yuv Y plane short (%d < %d)", len(im.Y), yNeed)
	}
	uvRows := (im.Height + 1) / 2
	uvWidth := ((im.Width + 1) / 2) * 2 * bps
	uvNeed := (uvRows-1)*im.Stride + uvWidth
	if len(im.CbCr) < uvNeed {
		return nil, fmt.Errorf("webrtc: yuv CbCr plane short (%d < %d)", len(im.CbCr), uvNeed)
	}

	dst := image.NewNRGBA(image.Rect(0, 0, im.Width, im.Height))
	var tbl yuv.Table
	tbl.For(im)
	// yuv.Table.Draw writes BGRA; swap B and R in place to produce NRGBA.
	tbl.Draw(dst.Pix, dst.Stride, dst.Bounds(), im, 0, 0, im.Height)
	for i := 0; i < len(dst.Pix); i += 4 {
		dst.Pix[i], dst.Pix[i+2] = dst.Pix[i+2], dst.Pix[i]
	}
	return dst, nil
}

// MixToMono averages interleaved multi-channel float32 PCM (for example,
// 3-channel drivers/apple/aop.Mic output) into a mono float32 slice.
func MixToMono(interleaved []float32, channels int) []float32 {
	if len(interleaved) == 0 {
		return nil
	}
	if channels <= 1 {
		out := make([]float32, len(interleaved))
		copy(out, interleaved)
		return out
	}
	frames := len(interleaved) / channels
	if frames == 0 {
		return nil
	}
	out := make([]float32, frames)
	inv := float32(1) / float32(channels)
	for i := range frames {
		var sum float32
		base := i * channels
		for c := range channels {
			sum += interleaved[base+c]
		}
		out[i] = sum * inv
	}
	return out
}

// ResamplePCM linearly resamples mono float32 PCM from srcRate to dstRate Hz.
func ResamplePCM(samples []float32, srcRate, dstRate int) []float32 {
	if len(samples) == 0 || srcRate <= 0 || dstRate <= 0 {
		return nil
	}
	if srcRate == dstRate {
		out := make([]float32, len(samples))
		copy(out, samples)
		return out
	}
	outLen := int(math.Round(float64(len(samples)) * float64(dstRate) / float64(srcRate)))
	if outLen < 1 {
		outLen = 1
	}
	out := make([]float32, outLen)
	ratio := float64(srcRate) / float64(dstRate)
	last := len(samples) - 1
	for i := range outLen {
		pos := float64(i) * ratio
		idx := int(pos)
		if idx >= last {
			out[i] = samples[last]
			continue
		}
		frac := float32(pos - float64(idx))
		out[i] = samples[idx] + (samples[idx+1]-samples[idx])*frac
	}
	return out
}

// Float32ToInt16 converts normalized [-1, 1] float32 PCM samples to signed 16-bit PCM.
func Float32ToInt16(samples []float32) []int16 {
	if len(samples) == 0 {
		return nil
	}
	out := make([]int16, len(samples))
	for i, s := range samples {
		if s > 1 {
			s = 1
		} else if s < -1 {
			s = -1
		}
		out[i] = int16(math.Round(float64(s) * 32767))
	}
	return out
}

// Int16ToFloat32 converts signed 16-bit PCM samples to normalized [-1, 1] float32.
func Int16ToFloat32(samples []int16) []float32 {
	if len(samples) == 0 {
		return nil
	}
	out := make([]float32, len(samples))
	const inv = 1.0 / 32768.0
	for i, s := range samples {
		out[i] = float32(float64(s) * inv)
	}
	return out
}

// EncodePCMU encodes linear 16-bit PCM samples into ITU-T G.711 u-law bytes.
func EncodePCMU(samples []int16) []byte {
	if len(samples) == 0 {
		return nil
	}
	out := make([]byte, len(samples))
	for i, s := range samples {
		out[i] = linearToULaw(s)
	}
	return out
}

// DecodePCMU decodes ITU-T G.711 u-law bytes into linear 16-bit PCM samples.
func DecodePCMU(ulaw []byte) []int16 {
	if len(ulaw) == 0 {
		return nil
	}
	out := make([]int16, len(ulaw))
	for i, b := range ulaw {
		out[i] = uLawToLinear(b)
	}
	return out
}

func linearToULaw(sample int16) byte {
	const (
		bias = 0x84
		clip = 32635
	)
	sign := byte(0)
	v := int(sample)
	if v < 0 {
		sign = 0x80
		v = -v
	}
	if v > clip {
		v = clip
	}
	v += bias
	exp := byte(7)
	for mask := 0x4000; (v&mask) == 0 && exp > 0; mask >>= 1 {
		exp--
	}
	mantissa := byte((v >> (exp + 3)) & 0x0f)
	return ^(sign | (exp << 4) | mantissa)
}

func uLawToLinear(u byte) int16 {
	const bias = 0x84
	u = ^u
	t := ((int(u&0x0f) << 3) + bias) << uint((u&0x70)>>4)
	t -= bias
	if u&0x80 != 0 {
		return int16(-t)
	}
	return int16(t)
}

// PCMChunker accumulates arbitrary-length mono float32 PCM blocks and emits
// fixed-size frames (for example, 20 ms WebRTC packets).
type PCMChunker struct {
	frameSize int
	buf       []float32
}

// NewPCMChunker creates a chunker emitting frames of frameSize samples.
func NewPCMChunker(frameSize int) *PCMChunker {
	if frameSize < 1 {
		frameSize = 1
	}
	return &PCMChunker{frameSize: frameSize}
}

// Push appends samples and calls onFrame for each complete frame. If onFrame
// returns false, Push stops immediately and returns false.
func (c *PCMChunker) Push(samples []float32, onFrame func([]float32) bool) bool {
	if len(samples) == 0 {
		return true
	}
	c.buf = append(c.buf, samples...)
	for len(c.buf) >= c.frameSize {
		frame := make([]float32, c.frameSize)
		copy(frame, c.buf[:c.frameSize])
		copy(c.buf, c.buf[c.frameSize:])
		c.buf = c.buf[:len(c.buf)-c.frameSize]
		if onFrame != nil && !onFrame(frame) {
			return false
		}
	}
	return true
}

// Buffered returns the number of samples currently held waiting for a full frame.
func (c *PCMChunker) Buffered() int { return len(c.buf) }

// Reset clears any buffered partial frame.
func (c *PCMChunker) Reset() { c.buf = c.buf[:0] }

// AudioRing is a bounded, thread-safe mono float32 ring buffer that feeds
// pull-based stereo float64 AudioSink.Play callbacks.
type AudioRing struct {
	mu     sync.Mutex
	buf    []float32
	head   int
	count  int
	closed bool
}

// NewAudioRing allocates an AudioRing holding up to capacity samples.
func NewAudioRing(capacity int) *AudioRing {
	if capacity < 1 {
		capacity = defaultOutputSampleRate / 5
	}
	return &AudioRing{buf: make([]float32, capacity)}
}

// Write appends mono float32 samples, dropping the oldest samples if full so
// real-time latency stays bounded.
func (r *AudioRing) Write(samples []float32) {
	if len(samples) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	capN := len(r.buf)
	if len(samples) >= capN {
		samples = samples[len(samples)-capN:]
		copy(r.buf, samples)
		r.head = 0
		r.count = capN
		return
	}
	for _, s := range samples {
		if r.count == capN {
			r.buf[r.head] = s
			r.head = (r.head + 1) % capN
		} else {
			tail := (r.head + r.count) % capN
			r.buf[tail] = s
			r.count++
		}
	}
}

// Next pulls one stereo float64 sample for AudioSink.Play. While open,
// underflows return silence (0, 0, true); once closed and drained, Next returns
// (0, 0, false).
func (r *AudioRing) Next() (left, right float64, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 {
		if r.closed {
			return 0, 0, false
		}
		return 0, 0, true
	}
	v := float64(r.buf[r.head])
	r.head = (r.head + 1) % len(r.buf)
	r.count--
	return v, v, true
}

// Len returns the number of buffered mono samples.
func (r *AudioRing) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// Close marks the ring closed so Next stops returning silence once drained.
func (r *AudioRing) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
}
