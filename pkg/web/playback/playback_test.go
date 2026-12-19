package playback

import (
	"image"
	"math"
	"testing"
)

// Minimal valid 1x1 VP8 keyframe (RFC 6386 bitstream from standard 1x1 lossy WebP).
var testVP8Keyframe1x1 = []byte{
	0x30, 0x01, 0x00, 0x9d, 0x01, 0x2a, 0x01, 0x00, 0x01, 0x00,
	0x02, 0x00, 0x34, 0x25, 0xa4, 0x00, 0x03, 0x70, 0x00, 0xfe,
	0xfb, 0x94, 0x00, 0x00,
}

func TestVP8DecodeVideoSinkAndAudioMixer(t *testing.T) {
	var got *image.NRGBA
	sink := NewVideoSink(func(img *image.NRGBA) { got = img })
	if err := sink.PushVP8(testVP8Keyframe1x1); err != nil {
		t.Fatalf("PushVP8: %v", err)
	}
	if sink.Frames() != 1 || got == nil || got.Bounds().Dx() != 1 || got.Bounds().Dy() != 1 {
		t.Fatalf("unexpected decoded VP8 frame: frames=%d img=%v", sink.Frames(), got)
	}

	mixer := NewAudioMixer(48000, 4800)
	pcm := make([]float32, 960)
	for i := range pcm {
		pcm[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/48000))
	}
	mixer.PushPCM(pcm, 0.5)
	rms := mixer.RMS()
	if rms < 0.1 || rms > 0.25 {
		t.Fatalf("expected RMS around 0.176, got %v", rms)
	}
	drained := mixer.Drain(480)
	if len(drained) != 480 {
		t.Fatalf("drained len=%d, want 480", len(drained))
	}
}
