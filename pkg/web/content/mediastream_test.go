package content

import (
	"bytes"
	"context"
	_ "embed"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/webm"
)

// liveWebM is beepWebM as it is recorded live: no length, no index, and
// clusters of unknown size.
//
//go:embed testdata/live.webm
var liveWebM []byte

// beepFrames is beepMP3 without what its first frame says about the file.
func beepFrames() []byte {
	b := beepMP3[skipID3(beepMP3):]
	h, _ := readMP3Header(b)
	return b[h.size:]
}

func openStream(t *testing.T, b []byte) mediaStream {
	t.Helper()
	r := bytes.NewReader(b)
	var st mediaStream
	var err error
	switch {
	case webm.IsEBML(b):
		st, err = openWebM(r, int64(len(b)))
	case isFrames(b):
		st, err = newFrames(r, int64(len(b)))
	default:
		st, err = newOgg(r, int64(len(b)))
	}
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// From any moment a stream gives the same samples at the same times as from
// the beginning, and begins early enough to decode what is wanted.
func TestStreamSeek(t *testing.T) {
	for name, b := range map[string][]byte{"webm": beepWebM, "live": liveWebM, "ogg": beepOgg, "six": sixOgg, "mp3": bytes.Repeat(beepFrames(), 5)} {
		st := openStream(t, b)
		st.play(st.tracks())
		all, err := readAll(st)
		if err != nil || len(all) < 20 {
			t.Fatalf("%s: %d samples, %v", name, len(all), err)
		}
		length := st.length()
		if name != "six" && name != "mp3" && (length-4*time.Second).Abs() > 50*time.Millisecond {
			t.Errorf("%s: %v long", name, length)
		}
		st = openStream(t, b)
		st.play(st.tracks())
		if (st.length() - length).Abs() > 100*time.Millisecond+length/20 {
			t.Errorf("%s: %v long, and %v in the end", name, st.length(), length)
		}
		for at := time.Duration(0); at < length; at += 90 * time.Millisecond {
			if err := st.seek(at); err != nil {
				t.Fatal(err)
			}
			got, err := readAll(st)
			if err != nil || len(got) == 0 {
				t.Fatalf("%s at %v: %d samples, %v", name, at, len(got), err)
			}
			kinds, key := map[string]bool{}, false
			for i, s := range got {
				if !kinds[s.track.Kind] {
					kinds[s.track.Kind] = true
					if s.decode > at+100*time.Millisecond {
						t.Errorf("%s at %v: %s begins at %v", name, at, s.track.Kind, s.decode)
					}
				}
				if s.track.Kind == "vide" && s.decode <= at {
					key = key || s.key
				}
				want := all[len(all)-len(got)+i]
				slack := time.Duration(0)
				if name == "mp3" { // of changing bit rate, and nothing says where what is
					slack = length / 20
				}
				if !bytes.Equal(s.data, want.data) || (s.decode-want.decode).Abs() > slack && !(i == 0 && s.decode <= want.end) {
					t.Fatalf("%s at %v: sample %d at %v isn't the one at %v", name, at, i, s.decode, want.decode)
				}
			}
			if kinds["vide"] && !key {
				t.Errorf("%s at %v: no key picture before it", name, at)
			}
			if name != "six" && name != "ogg" && len(got) == len(all) && at > 3*time.Second {
				t.Errorf("%s at %v: read from the beginning", name, at)
			}
		}
	}
}

// The loader keeps what is around the clock, wherever that goes: also to where
// it hasn't been yet.
func TestLoadStream(t *testing.T) {
	ways := [][]time.Duration{{0, 3 * time.Second, time.Second, 3950 * time.Millisecond, 0, 2 * time.Second}, {3 * time.Second}, {time.Second}, {2 * time.Second, 3 * time.Second}}
	for _, way := range ways {
		testLoadStream(t, way)
	}
}

func testLoadStream(t *testing.T, way []time.Duration) {
	for name, b := range map[string][]byte{"webm": beepWebM, "live": liveWebM, "ogg": beepOgg, "mp3": beepMP3} {
		pl := testPlayer(nil, nil)
		pl.bufs, pl.duration = nil, -1
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		pl.seek(way[0]) // before it begins
		go func() { done <- pl.loadStream(ctx, openStream(t, b)) }()
		for i, at := range way {
			if i > 0 {
				pl.seek(at)
			}
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
				pl.mu.Lock()
				ready, covers := pl.readyAt(at), len(pl.bufs) > 0
				for _, b := range pl.bufs {
					covers = covers && b.covers(at)
				}
				pl.mu.Unlock()
				if ready == 4 && covers {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("%s at %v: readyState %d", name, at, ready)
				}
			}
		}
		cancel()
		pl.close()
		if err := <-done; err != context.Canceled {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzStream(f *testing.F) {
	f.Add(beepWebM, 2000)
	f.Add(liveWebM, 3000)
	f.Add(beepOgg, 1500)
	f.Add(beepMP3, 2500)
	f.Fuzz(func(t *testing.T, b []byte, ms int) {
		var st mediaStream
		var err error
		r := bytes.NewReader(b)
		switch {
		case webm.IsEBML(b):
			st, err = openWebM(r, int64(len(b)))
		case isFrames(b):
			st, err = newFrames(r, int64(len(b)))
		default:
			st, err = newOgg(r, int64(len(b)))
		}
		if err != nil {
			return
		}
		st.play(st.tracks())
		for _, at := range []time.Duration{0, time.Duration(ms%100000) * time.Millisecond} {
			if st.seek(max(0, at)) != nil {
				return
			}
			n := 0
			for {
				s, err := st.next()
				if err != nil {
					break
				}
				if n += len(s); n > 10*len(b)+1000 {
					t.Fatal("it never ends")
				}
			}
		}
	})
}
