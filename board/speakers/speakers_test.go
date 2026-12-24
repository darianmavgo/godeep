package speakers

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"time"
)

// wave is a format as Windows writes it.
func wave(tag, channels, rate, bits int, mask uint32) []byte {
	le := binary.LittleEndian
	b := le.AppendUint16(nil, uint16(tag))
	b = le.AppendUint16(b, uint16(channels))
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*channels*bits/8))
	b = le.AppendUint16(b, uint16(channels*bits/8))
	b = le.AppendUint16(b, uint16(bits))
	if mask == 0 {
		return le.AppendUint16(b, 0)
	}
	le.PutUint16(b, tagExtensible)
	b = le.AppendUint16(b, 22)
	b = le.AppendUint16(b, uint16(bits))
	b = le.AppendUint32(b, mask)
	b = le.AppendUint32(b, uint32(tag))
	return append(b, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71)
}

func TestFormats(t *testing.T) {
	f32 := func(v ...float32) (b []byte) {
		for _, v := range v {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		return b
	}
	for _, c := range []struct {
		name string
		in   []byte
		l, r float64
		want []byte
	}{
		{"stereo", wave(tagFloat, 2, 48000, 32, 3), 0.5, -0.25, f32(0.5, -0.25)},
		{"stereo, short", wave(tagFloat, 2, 44100, 32, 0), 0.5, -0.25, f32(0.5, -0.25)},
		{"one", wave(tagFloat, 1, 48000, 32, 4), 0.5, -0.25, f32(0.125)},
		{"5.1", wave(tagFloat, 6, 48000, 32, 0x3f), 0.5, -0.25, f32(0.5, -0.25, 0, 0, 0, 0)},
		{"16 bit", wave(tagPCM, 2, 48000, 16, 0), 1, -1, []byte{0xff, 0x7f, 0x01, 0x80}},
		{"24 bit", wave(tagPCM, 2, 48000, 24, 0), 1, -1, []byte{0xff, 0xff, 0x7f, 0x01, 0, 0x80}},
		{"32 bit", wave(tagPCM, 2, 48000, 32, 3), 1, 0, []byte{0xff, 0xff, 0xff, 0x7f, 0, 0, 0, 0}},
		{"too loud", wave(tagFloat, 2, 48000, 32, 3), 900, math.Inf(-1), f32(1, -1)},
		{"no number", wave(tagFloat, 2, 48000, 32, 3), math.NaN(), 0, f32(0, 0)},
	} {
		f, err := parseFormat(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := bytes.Repeat([]byte{0xee}, f.frame())
		if f.write(got, c.l, c.r); !bytes.Equal(got, c.want) {
			t.Errorf("%s: % x, not % x", c.name, got, c.want)
		}
	}
	for name, b := range map[string][]byte{
		"nothing": nil, "cut": wave(tagFloat, 2, 48000, 32, 3)[:30], "8 bit": wave(tagPCM, 2, 48000, 8, 0),
		"no channels": wave(tagFloat, 0, 48000, 32, 0), "mp3": wave(0x55, 2, 48000, 16, 0), "no rate": wave(tagFloat, 2, 0, 32, 0),
	} {
		if f, err := parseFormat(b); err == nil {
			t.Errorf("%s: %v", name, f)
		}
	}
}

// What a device says is never written past the end of its samples.
func FuzzFormat(f *testing.F) {
	f.Add(wave(tagFloat, 2, 48000, 32, 3))
	f.Add(wave(tagPCM, 6, 48000, 24, 0x60f))
	f.Fuzz(func(t *testing.T, b []byte) {
		if f, err := parseFormat(b); err == nil {
			f.write(make([]byte, f.frame()), 1, -1)
		}
	})
}

// A tone keeps its pitch and its loudness at another rate, and what the rate
// can't have is gone.
func TestResample(t *testing.T) {
	for _, c := range []struct {
		rate, tone int
		want       float64
	}{
		{48000, 1000, 1}, {44100, 1000, 1}, {44100, 15000, 1}, {96000, 1000, 1}, {192000, 10000, 1}, {16000, 1000, 1}, {16000, 12000, 0},
	} {
		n := 0
		s := newResampler(c.rate, func() (float64, float64, bool) {
			v := math.Sin(2 * math.Pi * float64(c.tone) * float64(n) / Rate)
			n++
			return v, -v, n < Rate
		})
		worst, count := 0.0, 0
		for {
			l, r, ok := s.sample()
			if !ok {
				break
			}
			want := c.want * math.Sin(2*math.Pi*float64(c.tone)*float64(count)/float64(c.rate))
			if count > c.rate/100 {
				worst = max(worst, math.Abs(l-want), math.Abs(r+want))
			}
			count++
		}
		if worst > 0.01 || count < c.rate*99/100 || count > c.rate {
			t.Errorf("%d Hz at %d: off by %.4f, %d samples", c.tone, c.rate, worst, count)
		}
	}
}

func TestAhead(t *testing.T) {
	for _, c := range []struct {
		written, position, then, now uint64
		want                         time.Duration
	}{
		{960, 0, 0, 0, 20 * time.Millisecond},
		{48000, 10_000_000 * 95 / 100, 1000, 1000, 50 * time.Millisecond},
		{48000, 10_000_000 * 95 / 100, 1000, 101_000, 40 * time.Millisecond},
		{960, 10_000_000, 0, 0, 0}, // it ran dry
		{1 << 40, 0, 0, 0, 5 * time.Second},
	} {
		if got := ahead(c.written, 48000, c.position, 10_000_000, c.then, c.now); (got - c.want).Abs() > time.Microsecond {
			t.Errorf("%+v: %v", c, got)
		}
	}
	if New() != nil {
		t.Error("a test can be heard")
	}
}
