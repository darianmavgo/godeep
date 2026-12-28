package content

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/webm"
)

// beepWebM is whiteVideo with the tone of beepAudio in Opus.
//
//go:embed testdata/beep.webm
var beepWebM []byte

// The tone of beepAudio in Vorbis, and in a WAV file at 8 kHz.
var (
	//go:embed testdata/beep.ogg
	beepOgg []byte
	//go:embed testdata/beep.wav
	beepWAV []byte
)

func TestOpusTime(t *testing.T) {
	f, err := webm.Open(bytes.NewReader(beepWebM), int64(len(beepWebM)))
	if err != nil {
		t.Fatal(err)
	}
	for _, track := range f.Tracks {
		if track.Kind == "soun" {
			checkBeeps(t, track, beepWebM, f.Duration, 27*time.Millisecond) // 20, and 6.5 of its delay
			return
		}
	}
	t.Error("no sound")
}

func FuzzOpus(f *testing.F) {
	m, err := webm.Open(bytes.NewReader(beepWebM), int64(len(beepWebM)))
	if err != nil {
		f.Fatal(err)
	}
	for _, track := range m.Tracks {
		if track.Kind == "soun" {
			for i := 0; i < len(track.Samples); i += 20 {
				s := track.Samples[i]
				f.Add(beepWebM[s.Offset : s.Offset+int64(s.Size)])
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := newOpus(m.Tracks[0])
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			_, _ = d.Decode(b)
		}
	})
}

func TestOggAndWAVTime(t *testing.T) {
	track, samples, err := openOgg(beepOgg)
	if err != nil {
		t.Fatal(err)
	}
	length := samples[len(samples)-1].end
	if track.Codec != "vorb" || track.Rate != 44100 || length != 4*time.Second {
		t.Errorf("%s, %d Hz, %v", track.Codec, track.Rate, length)
	}
	d, _, _, err := openSound(track)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range samples { // the packets are as long as the headers say
		out, err := d.Decode(s.data)
		if err != nil {
			t.Fatal(err)
		}
		if got := time.Duration(len(out[0])) * time.Second / 44100; i < len(samples)-1 && (got-(s.end-s.decode)).Abs() > time.Microsecond {
			t.Errorf("packet %d: %v of sound for %v", i, got, s.end-s.decode)
		}
	}
	checkSamples(t, track, samples, 24*time.Millisecond)

	f, err := openWAV(bytes.NewReader(beepWAV), int64(len(beepWAV)))
	if err != nil {
		t.Fatal(err)
	}
	if f.Duration != 4*time.Second || f.Tracks[0].Rate != 8000 {
		t.Errorf("%v at %d Hz", f.Duration, f.Tracks[0].Rate)
	}
	checkBeeps(t, f.Tracks[0], beepWAV, f.Duration, 20*time.Millisecond)
}

func TestPCM(t *testing.T) {
	le := binary.LittleEndian
	float := func(v float32) []byte { return le.AppendUint32(nil, math.Float32bits(v)) }
	for _, c := range []struct {
		kind, bits uint16
		in         []byte
		want       float64
	}{
		{1, 8, []byte{192}, 0.5}, {1, 8, []byte{0}, -1},
		{1, 16, []byte{0, 0xc0}, -0.5}, {1, 24, []byte{0, 0, 0x40}, 0.5}, {1, 32, []byte{0, 0, 0, 0x80}, -1},
		{3, 32, float(0.25), 0.25}, {3, 32, float(1e9), 1}, {3, 32, float(float32(math.NaN())), 0},
		{3, 64, le.AppendUint64(nil, math.Float64bits(-0.75)), -0.75},
		{6, 8, []byte{0xaa}, 32256. / 32768}, {6, 8, []byte{0x55}, -8. / 32768},
		{7, 8, []byte{0x80}, 32124. / 32768}, {7, 8, []byte{0x00}, -32124. / 32768}, {7, 8, []byte{0xff}, 0},
	} {
		b := le.AppendUint16(nil, c.kind)
		b = le.AppendUint16(b, 1)
		b = le.AppendUint32(b, 48000)
		b = append(b, make([]byte, 6)...)
		d, err := newPCM(le.AppendUint16(b, c.bits))
		if err != nil {
			t.Fatal(err)
		}
		out, err := d.Decode(c.in)
		if err != nil || len(out) != 1 || len(out[0]) != 1 || math.Abs(float64(out[0][0])-c.want) > 1e-6 {
			t.Errorf("format %d, %d bits, %x: %v, %v, want %v", c.kind, c.bits, c.in, out, err, c.want)
		}
	}
}

// Headers whose numbers would take all memory, or never end, are refused.
func TestVorbisHeaders(t *testing.T) {
	track, _, err := openOgg(beepOgg)
	if err != nil {
		t.Fatal(err)
	}
	h, err := vorbisHeaders(track.Config)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := readVorbisSetup(h[0], h[2]); err != nil || v.channels != 1 || len(v.long) != 2 || v.long[0] || !v.long[1] {
		t.Errorf("%+v, %v", v, err)
	}
	for name, edit := range map[string]func(b []byte) []byte{
		"no entries":    func(b []byte) []byte { b[13], b[14], b[15] = 0, 0, 0; return b },
		"many entries":  func(b []byte) []byte { b[15] = 0xff; return b },
		"no dimensions": func(b []byte) []byte { b[11], b[12] = 0, 0; return b },
		"cut short":     func(b []byte) []byte { return b[:200] },
	} {
		if _, err := readVorbisSetup(h[0], edit(bytes.Clone(h[2]))); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// FuzzSoundFile opens damaged Ogg and WAV files and decodes them.
func FuzzSoundFile(f *testing.F) {
	f.Add(beepOgg)
	f.Add(sixOgg)
	f.Add(beepWAV[:2000])
	f.Fuzz(func(t *testing.T, b []byte) {
		var track *mp4.Track
		var samples []mediaSample
		if isWAV(b) {
			m, err := openWAV(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				return
			}
			track, samples = m.Tracks[0], samplesOf(m.Tracks[0], b, m.Duration, 0)
		} else {
			var err error
			if track, samples, err = openOgg(b); err != nil {
				return
			}
		}
		d, _, _, err := openSound(track)
		if err != nil {
			return
		}
		for i, s := range samples {
			if s.end < s.decode || i > 0 && s.decode < samples[i-1].decode {
				t.Fatalf("sample %d: %v to %v", i, s.decode, s.end)
			}
			_, _ = d.Decode(s.data)
		}
	})
}

// sixOgg has a tone of its own on each channel of 5.1: left 0.1, right 0.2,
// centre 0.3, surround 0.5 and 0.6, and the subwoofer 0.4, which the encoder
// made 0.53 (ffmpeg decodes it to that too).
//
//go:embed testdata/six.ogg
var sixOgg []byte

func TestVorbisChannels(t *testing.T) {
	track, samples, err := openOgg(sixOgg)
	if err != nil {
		t.Fatal(err)
	}
	d, _, _, err := openSound(track)
	if err != nil {
		t.Fatal(err)
	}
	var top [6]float64
	for i, s := range samples {
		out, err := d.Decode(s.data)
		if err != nil {
			t.Fatal(err)
		}
		if i < len(samples)/4 || i > len(samples)*3/4 {
			continue
		}
		for c := range out {
			for _, v := range out[c] {
				top[c] = max(top[c], math.Abs(float64(v)))
			}
		}
	}
	for c, want := range [6]float64{0.3, 0.1, 0.2, 0.5, 0.6, 0.53} { // as aac.Stereo takes them
		if math.Abs(top[c]-want) > 0.05 {
			t.Errorf("channel %d: %.2f, want %.2f", c, top[c], want)
		}
	}
}
