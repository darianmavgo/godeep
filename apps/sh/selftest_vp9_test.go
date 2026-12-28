package sh

import (
	"bytes"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/vp9"
	"github.com/darianmavgo/puremedia/vp9/clips"
	"github.com/darianmavgo/puremedia/webm"
)

// The WebM that TestVP9 plays is whole, and each of its packets has a picture.
func TestWebMOfClip(t *testing.T) {
	for _, c := range clips.All {
		if c.Name != "1080p" {
			continue
		}
		packets, err := vp9.Packets(c.Data)
		if err != nil {
			t.Fatal(err)
		}
		if len(packets) != len(c.Sums) {
			t.Fatalf("%d packets for %d pictures", len(packets), len(c.Sums))
		}
		b := webmOf(packets, 60, 2)
		f, err := webm.Open(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		tr := f.Tracks[0]
		if len(tr.Samples) != 120 || tr.Codec != "vp09" || tr.Width != 1920 || !tr.Samples[0].Key {
			t.Errorf("%d samples of %s, %d wide", len(tr.Samples), tr.Codec, tr.Width)
		}
		if at := tr.Samples[90].Show; at != 1500*time.Millisecond {
			t.Errorf("the 91st picture is at %v", at)
		}
	}
	const log = "video 1: at 9.9 s: 28.0 pictures a second, 1 left out, one up for 70 ms at most; x\n" +
		"video 1: at 19.9 s: 30.0 pictures a second, 0 left out, one up for 40 ms at most; x\n"
	if m := vp9Pace.FindStringSubmatch(lastPace(log, 0)); m == nil || m[1] != "30.0" {
		t.Errorf("the pace is %q", m)
	}
}
