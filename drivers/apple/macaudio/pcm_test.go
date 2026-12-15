package macaudio

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestPeriodAlignment(t *testing.T) {
	if PeriodBytes != PeriodFrames*BytesPerFrame {
		t.Fatalf("PeriodBytes = %d", PeriodBytes)
	}
	if PeriodBytes%16 != 0 {
		t.Fatalf("period %d is not a multiple of 16", PeriodBytes)
	}
	if SilenceFrames != 2400 {
		t.Fatalf("silence = %d frames", SilenceFrames)
	}
}

func TestCrossover(t *testing.T) {
	s := NewSplit()
	var dc [Channels]float64
	for i := 0; i < SampleRate/10; i++ {
		dc = s.Frame(1, 0)
	}
	if math.Abs(dc[0]-OutputPeak) > 0.02 || math.Abs(dc[4]-dc[0]) > 1e-9 {
		t.Fatalf("DC left landed on %v", dc)
	}
	if math.Abs(dc[2]) > 0.02 || math.Abs(dc[1]) > 1e-6 || math.Abs(dc[3]) > 1e-6 || math.Abs(dc[5]) > 1e-6 {
		t.Fatalf("DC leaked: %v", dc)
	}

	skip := SampleRate / 10
	woofer, tweeter := toneRMS(100, SampleRate/2, skip)
	if tweeter > 0.2*woofer {
		t.Fatalf("100 Hz tweeter RMS %g is not well below woofer %g", tweeter, woofer)
	}
	woofer, tweeter = toneRMS(4000, SampleRate/2, skip)
	if tweeter <= woofer {
		t.Fatalf("4 kHz tweeter RMS %g, woofer %g", tweeter, woofer)
	}
}

func TestPeakClamp(t *testing.T) {
	s := NewSplit()
	for i := 0; i < 1000; i++ {
		f := s.Frame(10, -10)
		for _, v := range f {
			if v > OutputPeak+1e-9 || v < -OutputPeak-1e-9 {
				t.Fatalf("sample %g outside ±%g", v, OutputPeak)
			}
		}
	}
}

func TestLeadSilence(t *testing.T) {
	m := NewMix(OdeToJoy())
	var period [PeriodBytes]byte
	for i := range period {
		period[i] = 0xff
	}
	n, done := WritePeriod(period[:], m)
	if n != PeriodBytes || done {
		t.Fatalf("first period n=%d done=%v", n, done)
	}
	if !bytes.Equal(period[:], make([]byte, PeriodBytes)) {
		t.Fatal("first period is not silence")
	}
	n, done = WritePeriod(period[:], m)
	if done || n != PeriodBytes {
		t.Fatalf("second period n=%d done=%v", n, done)
	}
	leadLeft := (SilenceFrames - PeriodFrames) * BytesPerFrame
	if !bytes.Equal(period[:leadLeft], make([]byte, leadLeft)) {
		t.Fatal("second period still owed leading silence")
	}
	if bytes.Equal(period[leadLeft:], make([]byte, PeriodBytes-leadLeft)) {
		t.Fatal("second period has no song after the silence")
	}
}

func TestOdeToJoy(t *testing.T) {
	if OdeFrames() != 30*int(0.29*SampleRate) {
		t.Fatalf("frames = %d", OdeFrames())
	}
	next := OdeToJoy()
	left, right, ok := next()
	if !ok || left != 0 || right != 0 {
		t.Fatalf("first sample %g %g ok=%v", left, right, ok)
	}
	var n int
	var peak float64
	var crossings int
	var prev float64
	quarter := odeQuarter()
	for {
		l, r, ok := next()
		if !ok {
			break
		}
		if l != r {
			t.Fatal("ode is not mono")
		}
		if l > 1 || l < -1 {
			t.Fatalf("sample %g", l)
		}
		if math.Abs(l) > peak {
			peak = math.Abs(l)
		}
		if n < quarter && prev < 0 && l >= 0 {
			crossings++
		}
		prev = l
		n++
	}
	// The first call already consumed one sample.
	if n+1 != OdeFrames() {
		t.Fatalf("produced %d, want %d", n+1, OdeFrames())
	}
	if peak < 0.5 {
		t.Fatalf("peak %g", peak)
	}
	// E4 is about 330 Hz, so a 0.29 s note crosses zero about 95 times.
	if crossings < 70 || crossings > 120 {
		t.Fatalf("E4 zero crossings %d", crossings)
	}
}

func TestWAVRoundTrip(t *testing.T) {
	samples := []int16{0, 0, 16000, -16000, 32767, -32768}
	st, err := Open(bytes.NewReader(wavPCM(samples, SampleRate)))
	if err != nil {
		t.Fatal(err)
	}
	if st.Frames != len(samples)/2 {
		t.Fatalf("frames %d", st.Frames)
	}
	for i := 0; i < len(samples); i += 2 {
		l, r, ok := st.Next()
		if !ok {
			t.Fatal("short read")
		}
		if math.Abs(l-float64(samples[i])/32768) > 1e-4 || math.Abs(r-float64(samples[i+1])/32768) > 1e-4 {
			t.Fatalf("frame %d: %g %g", i/2, l, r)
		}
	}
	if _, _, ok := st.Next(); ok {
		t.Fatal("extra frame")
	}
	if _, err := Open(bytes.NewReader(wavPCM(samples, 44100))); err == nil {
		t.Fatal("44100 Hz WAV was accepted")
	}
}

func wavPCM(samples []int16, rate int) []byte {
	var body []byte
	for _, s := range samples {
		body = binary.LittleEndian.AppendUint16(body, uint16(s))
	}
	var fmtChunk []byte
	fmtChunk = binary.LittleEndian.AppendUint16(fmtChunk, 1)
	fmtChunk = binary.LittleEndian.AppendUint16(fmtChunk, 2)
	fmtChunk = binary.LittleEndian.AppendUint32(fmtChunk, uint32(rate))
	fmtChunk = binary.LittleEndian.AppendUint32(fmtChunk, uint32(rate*4))
	fmtChunk = binary.LittleEndian.AppendUint16(fmtChunk, 4)
	fmtChunk = binary.LittleEndian.AppendUint16(fmtChunk, 16)
	var out []byte
	out = append(out, []byte("RIFF")...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+8+len(fmtChunk)+8+len(body)))
	out = append(out, []byte("WAVE")...)
	out = append(out, []byte("fmt ")...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(fmtChunk)))
	out = append(out, fmtChunk...)
	out = append(out, []byte("LIST")...)
	out = binary.LittleEndian.AppendUint32(out, 4)
	out = append(out, []byte("INFO")...)
	out = append(out, []byte("data")...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(body)))
	out = append(out, body...)
	return out
}

func toneRMS(freq float64, n, skip int) (woofer, tweeter float64) {
	s := NewSplit()
	var ws, ts float64
	count := 0
	for i := 0; i < n; i++ {
		x := math.Sin(2 * math.Pi * freq * float64(i) / SampleRate)
		f := s.Frame(x, 0)
		if i < skip {
			continue
		}
		ws += f[0] * f[0]
		ts += f[2] * f[2]
		count++
	}
	return math.Sqrt(ws / float64(count)), math.Sqrt(ts / float64(count))
}
