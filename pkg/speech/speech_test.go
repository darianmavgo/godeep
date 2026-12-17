package speech

import (
	"encoding/binary"
	"math"
	"os"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for in, want := range map[string]string{
		"Low battery: 12% left.": "low battery , twelve percent left .",
		"1,204 files, 3.14":      "one thousand two hundred four files , three point one four",
		"MacBook ssh CPU":        "mac book s# s# h# c# p# u#",
		"term1 · sh":             "term one , s# h#",
		"007 2026":               "zero zero seven two thousand twenty six",
		"1234567890123":          "one two three four five six seven eight nine zero one two three",
		"…'' \x00 é 漢字":          "",
	} {
		if got := strings.Join(Words(in), " "); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestSpelling(t *testing.T) {
	for w, want := range map[string]string{
		"make": "M EY1 K", "time": "T AY1 M", "light": "L AY1 T", "nation": "N EY1 SH AX N", "house": "HH AW1 S",
		"walked": "W AO1 K T", "thing": "TH IH1 NG", "quick": "K W IH1 K", "city": "S IH1 T IY", "phone": "F OW1 N",
	} {
		if got := strings.Join(word(w), " "); got != want {
			t.Errorf("%s: %s, want %s", w, got, want)
		}
	}
	for c, rs := range rules {
		for _, r := range rs {
			for _, p := range r.out {
				p = strings.TrimSuffix(p, "1")
				if _, ok := phones[p]; !ok && p != "CH" && p != "JH" && p != "WH" {
					t.Errorf("rule %c %v: no phoneme %s", c, r, p)
				}
			}
		}
	}
	for w, ph := range words {
		for _, p := range ph {
			p = strings.TrimSuffix(p, "1")
			if _, ok := phones[p]; !ok && p != "CH" && p != "JH" {
				t.Errorf("%s: no phoneme %s", w, p)
			}
		}
	}
}

func TestSpeak(t *testing.T) {
	next := Speak("Hello, this is godeep. Is it loud enough?", 48000, 170)
	n, peak, sum := 0, 0.0, 0.0
	for {
		v, ok := next()
		if !ok {
			break
		}
		if math.IsNaN(v) || v < -1 || v > 1 {
			t.Fatalf("sample %d is %v", n, v)
		}
		n++
		peak = max(peak, math.Abs(v))
		sum += v * v
	}
	secs, rms := float64(n)/48000, math.Sqrt(sum/float64(n))
	if secs < 1.5 || secs > 6 || peak < 0.2 || rms < 0.03 {
		t.Errorf("%.1f s, peak %.2f, rms %.3f", secs, peak, rms)
	}
	if _, ok := Speak("", 48000, 0)(); ok {
		t.Error("nothing made a sound")
	}
}

// TestWriteWAV writes SPEECH_TEXT to SPEECH_WAV, to listen to.
func TestWriteWAV(t *testing.T) {
	file := os.Getenv("SPEECH_WAV")
	if file == "" {
		t.Skip("SPEECH_WAV isn't set")
	}
	var pcm []byte
	next := Speak(os.Getenv("SPEECH_TEXT"), 16000, 150)
	for v, ok := next(); ok; v, ok = next() {
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(v*30000)))
	}
	h := []byte("RIFF....WAVEfmt ")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(pcm)))
	for _, v := range []uint32{16, 1 | 1<<16, 16000, 32000, 2 | 16<<16} {
		h = binary.LittleEndian.AppendUint32(h, v)
	}
	h = binary.LittleEndian.AppendUint32(append(h, "data"...), uint32(len(pcm)))
	if err := os.WriteFile(file, append(h, pcm...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func FuzzSpeak(f *testing.F) {
	f.Add("Hello 12 %")
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 60 {
			return
		}
		next := Speak(s, 8000, 400)
		for _, ok := next(); ok; _, ok = next() {
		}
	})
}
