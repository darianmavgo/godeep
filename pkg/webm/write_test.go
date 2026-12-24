package webm

import (
	"bytes"
	"testing"
	"time"
)

// Files read back as they were written, whole and in parts.
func TestWriter(t *testing.T) {
	video, sound := WriteTrack{Codec: "V_VP8", Width: 320, Height: 200}, WriteTrack{Codec: "A_OPUS", Private: []byte("OpusHead\x01\x02\x00\x00\x80\xbb\x00\x00\x00\x00\x00"), Rate: 48000, Channels: 2, Bits: 32}
	for name, live := range map[string]bool{"whole": false, "parts": true} {
		w := NewWriter("webm", live, video, sound)
		var file []byte
		for i := range 100 {
			w.Add(0, time.Duration(i)*40*time.Millisecond, i%30 == 0, bytes.Repeat([]byte{byte(i)}, 10*i))
			w.Add(1, time.Duration(i)*20*time.Millisecond, true, []byte{byte(i), 1})
			w.Add(1, time.Duration(i)*20*time.Millisecond+2*time.Second, true, []byte{byte(i), 2})
			if live && i%25 == 24 {
				file = append(file, w.Take()...)
			}
		}
		file = append(file, w.End()...)
		f, err := Open(bytes.NewReader(file), int64(len(file)))
		if err != nil {
			t.Fatal(name, err)
		}
		if len(f.Tracks) != 2 || f.Tracks[0].Width != 320 || len(f.Tracks[0].Samples) != 100 || len(f.Tracks[1].Samples) != 200 {
			t.Fatalf("%s: %d tracks, %d and %d blocks", name, len(f.Tracks), len(f.Tracks[0].Samples), len(f.Tracks[1].Samples))
		}
		for i, s := range f.Tracks[0].Samples {
			if s.Size != 10*i || i > 0 && (file[s.Offset] != byte(i)) {
				t.Fatalf("%s: block %d is another", name, i)
			}
		}
		s, err := OpenStream(bytes.NewReader(file), int64(len(file)))
		if err != nil {
			t.Fatal(name, err)
		}
		if err := s.Seek(3 * time.Second); err != nil {
			t.Fatal(name, err)
		}
		if !live && f.Duration < 3900*time.Millisecond {
			t.Error(name, "lasts", f.Duration)
		}
	}
	if b := NewWriter("webm", false, video).End(); !IsEBML(b) {
		t.Error("an empty file is none")
	}
}
