package aac

import (
	"encoding/binary"
	"math"
	"os"
	"testing"
)

// adts takes the first ADTS frame off b, with the decoder's configuration for it.
func adts(b []byte) (config, frame, rest []byte) {
	n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5
	rate, channels := b[2]>>2&15, b[2]&1<<2|b[3]>>6
	return []byte{(b[2]>>6+1)<<3 | rate>>1, rate<<7 | channels<<3}, b[7:n], b[n:]
}

// testdata/high.aac and stereo.aac are HE-AAC of versions 1 and 2: the low half
// is of Chromium's bear-audio-implicit-he-aac files, and the high half and the
// second channel are made up at random, for all that the standard allows. The
// .s16 files are what Google Chrome 151's decodeAudioData gives. (Whole files
// agree to 130 dB. Not compared: the first frame of version 2, which Chrome
// fades in from silence, and the phases of version 2, whose lowest bands
// Chrome turns otherwise than the standard.)
func TestHigh(t *testing.T) {
	for _, c := range []struct {
		name string
		from int
	}{{"high", 0}, {"stereo", 1}} {
		b, err := os.ReadFile("testdata/" + c.name + ".aac")
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + c.name + ".s16")
		if err != nil {
			t.Fatal(err)
		}
		config, _, _ := adts(b)
		d, err := NewDecoder(config)
		if err != nil || d.Rate != 24000 {
			t.Fatal(d, err)
		}
		for i := 0; len(b) > 0; i++ {
			_, frame, rest := adts(b)
			b = rest
			out, err := d.Decode(frame)
			if err != nil || len(out) != 2 || d.Rate != 48000 || len(out[0]) != 2048 || len(out[1]) != 2048 {
				t.Fatal(c.name, i, len(out), d.Rate, err)
			}
			worst := 0.0
			for j := range out[0] {
				for _, x := range out {
					w := float64(int16(binary.LittleEndian.Uint16(want)))
					want = want[2:]
					if math.Abs(w) < 32767 {
						worst = max(worst, math.Abs(float64(x[j])*32768-w))
					}
				}
			}
			if i >= c.from && worst > 1.5 {
				t.Errorf("%s: frame %d is %g off", c.name, i, worst)
			}
		}
		if len(want) != 0 {
			t.Error(c.name, len(want), "bytes missing")
		}
	}
}

// Every code of the books for the high half can be read, and only those.
func TestHighBooks(t *testing.T) {
	for _, books := range [][10]bookData{sbrBookData, psBookData} {
		for n, b := range books {
			sum := 0.0
			seen := map[byte]bool{}
			for i := 0; i < len(b.codes); i += 2 {
				sum += math.Pow(2, -float64(b.codes[i+1]))
				if seen[b.codes[i]] {
					t.Errorf("book %d has %d twice", n, b.codes[i])
				}
				seen[b.codes[i]] = true
			}
			if sum != 1 {
				t.Errorf("book %d fills %g of its codes", n, sum)
			}
		}
	}
}

// Splitting sound into 64 bands and putting them together gives it back, later.
func TestBands(t *testing.T) {
	var a analysis
	var s synthesis
	in := make([]float32, 0, 4096)
	var out []float32
	for i := range 4096 { // a rising tone
		in = append(in, float32(math.Sin(float64(i*i)/9000)))
	}
	for i := 0; i < len(in); i += coreBands {
		var x [allBands]complex128
		a.slot(in[i:i+coreBands], x[:coreBands])
		y := make([]float32, allBands)
		s.slot(x[:], y)
		out = append(out, y...)
	}
	best := 1e9
	for lag := 0; lag < 1500; lag++ {
		worst := 0.0
		for i := 1000; i < 3000 && worst < best; i++ {
			worst = max(worst, math.Abs(float64(out[2*i+lag]-in[i])))
		}
		best = min(best, worst)
	}
	if best > 4e-3 { // the banks are not quite exact
		t.Errorf("%g off", best)
	}
}

func FuzzHigh(f *testing.F) {
	for _, name := range []string{"high", "stereo"} {
		b, err := os.ReadFile("testdata/" + name + ".aac")
		if err != nil {
			f.Fatal(err)
		}
		for range 6 {
			_, one, rest := adts(b)
			_, two, _ := adts(rest)
			f.Add(one, two, name == "high")
			b = rest
		}
	}
	f.Fuzz(func(t *testing.T, one, two []byte, pair bool) {
		config := []byte{0x13, 0x08} // 24 kHz, one channel
		if pair {
			config[1] = 0x10
		}
		d, err := NewDecoder(config)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range [][]byte{one, two, one, two} {
			out, _ := d.Decode(b)
			l, r := Stereo(out)
			if len(l) != len(r) {
				t.Error(len(l), len(r))
			}
		}
	})
}
