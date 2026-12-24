package content

import (
	"io"
	"testing"
	"time"

	"bytes"
)

// Sound as numbers in Matroska: 960 bytes are 10 ms, though the file says
// that a frame is 584 years long.
func TestMatroskaNumbers(t *testing.T) {
	b := testFile(t, "testdata/numbers.mka")
	m, err := openWebM(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	track := m.tracks()[0]
	if track.Codec != "pcm" {
		t.Fatalf("the sound is %s", track.Codec)
	}
	d, rate, _, err := openSound(track)
	if err != nil || rate != 48000 {
		t.Fatalf("%v Hz, %v", rate, err)
	}
	m.play(m.tracks())
	n := 0
	for {
		all, err := m.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range all {
			out, err := d.Decode(s.data)
			if err != nil || len(out) != 1 || s.end-s.show != time.Duration(len(out[0]))*time.Second/48000 {
				t.Fatalf("%d channels from %v to %v, %v", len(out), s.show, s.end, err)
			}
			n += len(out[0])
		}
	}
	if n < 2400 {
		t.Errorf("%d samples", n)
	}
}
