package content

import (
	"bytes"
	_ "embed"
	"testing"
	"time"

	"godeep/pkg/webm"
)

// beepWebM is whiteVideo with the tone of beepAudio in Opus.
//
//go:embed testdata/beep.webm
var beepWebM []byte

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
