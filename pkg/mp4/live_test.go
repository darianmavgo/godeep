package mp4

import (
	"bytes"
	"testing"
	"time"
)

// What a Live makes, in one go or in parts, has all samples at their times.
func TestLive(t *testing.T) {
	video := LiveTrack{Codec: "vp09", Config: VP9Config(320, 200), Width: 320, Height: 200}
	sound := LiveTrack{Codec: "Opus", Config: OpusConfig(48000, 2), Rate: 48000, Channels: 2}
	for _, live := range []bool{false, true} {
		for _, tracks := range [][]LiveTrack{{video, sound}, {sound, video}, {video}, {sound}} {
			w := NewLive(live, tracks...)
			var file []byte
			for i := range 300 {
				for k, track := range tracks {
					at := time.Duration(i) * 20 * time.Millisecond
					if track.Width > 0 {
						at = time.Duration(i) * 40 * time.Millisecond
					}
					w.Add(k, at, track.Width == 0 || i%30 == 0, bytes.Repeat([]byte{byte(i), byte(k)}, 1+i%7))
				}
				if live && i%70 == 69 {
					file = append(file, w.Take()...)
				}
			}
			file = append(file, w.End()...)
			f, err := Open(bytes.NewReader(file), int64(len(file)))
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Tracks) != len(tracks) {
				t.Fatalf("live %v: %d tracks of %d", live, len(f.Tracks), len(tracks))
			}
			for k, got := range f.Tracks {
				if len(got.Samples) != 300 {
					t.Fatalf("live %v, track %d of %d: %d samples", live, k, len(tracks), len(got.Samples))
				}
				step := 20 * time.Millisecond
				if tracks[k].Width > 0 {
					step *= 2
				}
				for i, s := range got.Samples {
					if d := s.Show - time.Duration(i)*step; d < -time.Millisecond || d > time.Millisecond {
						t.Fatalf("live %v, track %d: sample %d at %v", live, k, i, s.Show)
					}
					if want := bytes.Repeat([]byte{byte(i), byte(k)}, 1+i%7); !bytes.Equal(file[s.Offset:][:s.Size], want) {
						t.Fatalf("live %v, track %d: sample %d has %x, not %x", live, k, i, file[s.Offset:][:s.Size], want)
					}
					if key := tracks[k].Width == 0 || i%30 == 0; s.Key != key {
						t.Fatalf("live %v, track %d: sample %d: key %v", live, k, i, s.Key)
					}
				}
			}
			if !live && (f.Duration < 6*time.Second || f.Duration > 12100*time.Millisecond) {
				t.Errorf("%v long", f.Duration)
			}
		}
	}
	if b := NewLive(false, video).End(); len(b) < 100 {
		t.Error("an empty file has no head")
	}
}
