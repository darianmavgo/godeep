package content

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
)

// beepMP3 is the sound of beepAudio as LAME writes it: one channel, each
// frame as long as it needs, and a tag before them.
//
//go:embed testdata/beep.mp3
var beepMP3 []byte

// beepMP3InMP4 has the frames of beepMP3 in an MP4 (ffmpeg -c copy).
//
//go:embed testdata/beep-mp3.mp4
var beepMP3InMP4 []byte

// An MP4's mp4a track may be MP3, and has the same sound then.
func TestMP3InMP4(t *testing.T) {
	f, err := mp4.Open(bytes.NewReader(beepMP3InMP4), int64(len(beepMP3InMP4)))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Tracks) != 1 || f.Tracks[0].Codec != "mp3" || f.Tracks[0].Rate != 44100 {
		t.Fatalf("%+v", f.Tracks)
	}
	track := f.Tracks[0]
	_, frames, err := openFrames(beepMP3)
	if err != nil {
		t.Fatal(err)
	}
	if len(track.Samples) != len(frames) {
		t.Fatalf("%d frames, want %d", len(track.Samples), len(frames))
	}
	d, rate, _, err := openSound(track)
	if err != nil || rate != 44100 {
		t.Fatal(rate, err)
	}
	top := float32(0)
	for i := range track.Samples {
		b, err := track.Read(bytes.NewReader(beepMP3InMP4), i, nil)
		if err != nil || !bytes.Equal(b, frames[i].data) {
			t.Fatalf("frame %d differs (%v)", i, err)
		}
		out, err := d.Decode(b)
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		for _, v := range out[0] {
			top = max(top, v)
		}
	}
	if top < 0.3 {
		t.Errorf("the loudest is %.2f", top)
	}
	var p Page
	for _, c := range []string{"mp3", "mp4a.69", "mp4a.6B"} {
		if a, b := p.mediaType(`audio/mp4; codecs="`+c+`"`), p.mediaType(`audio/mpeg; codecs="`+c+`"`); a != "probably" || b != "probably" {
			t.Errorf("%s: %q, %q", c, a, b)
		}
	}
	for _, c := range []string{"mp4a.6b", "MP4A.6B", "Mp3", "mp4a.68"} { // Chromium 162 knows no such names
		if a, b := p.mediaType(`audio/mp4; codecs="`+c+`"`), p.mediaType(`audio/mpeg; codecs="`+c+`"`); a != "" || b != "" {
			t.Errorf("%s: %q, %q", c, a, b)
		}
	}
}

func TestMP3(t *testing.T) {
	if !isFrames(beepMP3) || !isFrames(beepMP3[skipID3(beepMP3):]) || isFrames(beepAudio) || isFrames([]byte("<html>")) {
		t.Error("isMP3")
	}
	track, frames, err := openFrames(beepMP3)
	if err != nil {
		t.Fatal(err)
	}
	if end := frames[len(frames)-1].end; track.Rate != 44100 || track.Channels != 1 || end < 4*time.Second || end > 4100*time.Millisecond {
		t.Errorf("%d Hz, %d channels, %v", track.Rate, track.Channels, end)
	}
	// From anywhere, what is given for a moment is the sound of that moment.
	pl := testPlayer(nil, frames)
	pl.volume, pl.running = 1, true
	const slack = 60 * time.Millisecond // the encoder's delay and a frame
	for at := 400 * time.Millisecond; at < 3700*time.Millisecond; at += 33 * time.Millisecond {
		pl.base, pl.since = at, time.Now()
		s := &soundStream{pl: pl}
		s.fill()
		top := 0.0
		for _, v := range s.left {
			top = max(top, math.Abs(float64(v)))
		}
		into := (at + 500*time.Millisecond) % time.Second
		switch {
		case into > slack && into < 80*time.Millisecond && top < 0.3:
			t.Errorf("at %v: %.2f, want the tone", at, top)
		case into > 100*time.Millisecond+slack && into < time.Second-slack && top > 0.05:
			t.Errorf("at %v: %.2f, want silence", at, top)
		}
	}
	for _, bad := range [][]byte{nil, beepMP3[:200], bytes.Repeat([]byte{0xff}, 5000)} {
		if _, _, err := openFrames(bad); err == nil {
			t.Errorf("%d bad bytes were taken for an MP3", len(bad))
		}
	}
}

func FuzzMP3(f *testing.F) {
	f.Add(beepMP3[:3000])
	f.Fuzz(func(t *testing.T, b []byte) {
		_, frames, err := openFrames(b)
		if err != nil {
			return
		}
		var d mp3Decoder
		for _, s := range frames[:min(len(frames), 20)] {
			_, _ = d.Decode(s.data)
		}
	})
}

// A file is read in parts around the clock, and only those.
func TestMediaFileInParts(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("ETag", `"1"`)
		http.ServeContent(w, r, "beep.mp4", time.Time{}, bytes.NewReader(beepAudio))
	}))
	defer srv.Close()
	fetcher := withAAC()
	f := &mediaFile{ctx: t.Context(), step: 700, get: func(ctx context.Context, h http.Header, _ int64) (*fetch.Response, error) {
		return fetcher.Do(ctx, fetch.Request{URL: srv.URL, Header: h})
	}}
	if err := f.open(); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(beepAudio))
	if n, err := f.ReadAt(got, 0); n != len(got) || err != nil || !bytes.Equal(got, beepAudio) {
		t.Fatalf("read %d of %d: %v", n, len(got), err)
	}
	if n, err := f.ReadAt(got, 5000); n != len(got)-5000 || err == nil {
		t.Errorf("past the end: %d, %v", n, err)
	}
	if n := int(asked.Load()); n > len(beepAudio)/700*2 || f.whole != nil || len(f.blocks) > fileBlocks {
		t.Errorf("%d requests, %d blocks kept", n, len(f.blocks))
	}

	pl := testPlayer(nil, nil)
	pl.bufs, pl.duration = nil, -1
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- pl.load(ctx, f) }()
	defer func() {
		cancel()
		pl.close()
		<-done
	}()
	ready := func(at time.Duration) {
		t.Helper()
		pl.seek(at)
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			pl.mu.Lock()
			r := pl.readyAt(at)
			pl.mu.Unlock()
			if r == 4 {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("at %v: readyState %d", at, r)
			}
		}
	}
	for _, at := range []time.Duration{0, 3 * time.Second, time.Second, 3990 * time.Millisecond, 0} {
		ready(at)
	}
}

func TestContentRange(t *testing.T) {
	if from, size, err := contentRange("bytes 100-199/1234"); from != 100 || size != 1234 || err != nil {
		t.Error(from, size, err)
	}
	for _, bad := range []string{"", "bytes */12", "bytes 0-1/*", "bytes 9-10/9"} {
		if _, _, err := contentRange(bad); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

// Each kind of address plays in the page, with a click on the controls.
func TestMediaFilesPlay(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(beepMP3)) // and no CORS
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.mp3", "/away.mp3":
			if r.URL.Path == "/away.mp3" {
				http.Redirect(w, r, other.URL, http.StatusFound)
				return
			}
			http.ServeContent(w, r, "a.mp3", time.Time{}, bytes.NewReader(beepMP3))
		case "/whole.mp4": // a server without Range
			w.Write(beepAudio)
		case "/a.webm":
			http.ServeContent(w, r, "a.webm", time.Time{}, bytes.NewReader(beepWebM))
		case "/a.aac":
			http.ServeContent(w, r, "a.aac", time.Time{}, bytes.NewReader(beepAAC))
		case "/a.ogg":
			http.ServeContent(w, r, "a.ogg", time.Time{}, bytes.NewReader(beepOgg))
		case "/whole.wav":
			w.Write(beepWAV)
		case "/bad.mp3":
			fmt.Fprint(w, "<html>not here</html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	for name, b := range map[string][]byte{"beep.mp4": beepAudio, "beep.mp3": beepMP3, "mp3.mp4": beepMP3InMP4, "beep.wav": beepWAV} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	local := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(dir), "/") + "/page.html"}).String()

	for _, c := range []struct {
		page, src string
		plays     bool
	}{
		{srv.URL, "/a.mp3", true},
		{srv.URL, "/away.mp3", true},
		{srv.URL, other.URL + "/x.mp3", true},
		{srv.URL, "/whole.mp4", true},
		{srv.URL, "/a.webm", true},
		{srv.URL, "/a.aac", true},
		{srv.URL, "/a.ogg", true},
		{srv.URL, "/whole.wav", true},
		{local, "beep.wav", true},
		{srv.URL, "/bad.mp3", false},
		{srv.URL, "/gone.mp4", false},
		{srv.URL, "file:///etc/passwd", false},
		{local, "beep.mp4", true},
		{local, "beep.mp3", true},
		{local, "mp3.mp4", true},
		{local, "gone.mp3", false},
	} {
		video := `<video id=v controls width=400 height=200><source src="` + c.src + `"></video>`
		if !c.plays { // a source that fails would leave the video without an error
			video = `<video id=v controls width=400 height=200 src="` + c.src + `"></video>`
		}
		p, err := LoadHTMLWithOptions(t.Context(), c.page, `<!doctype html>`+video+`
			<script>const v = document.getElementById("v"); globalThis.log = []; for (const e of ["play", "playing", "seeked", "error"]) v.addEventListener(e, () => log.push(e))</script>`,
			Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		n := p.Doc.ByID("v")
		b := layout.FindBox(p.LayoutBox(800, nil), n)
		until := func(what string, ok func() bool) {
			t.Helper()
			for end := time.Now().Add(8 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
				p.Tick()
				if time.Now().After(end) {
					t.Fatalf("%s: %s: %+v, %v", c.src, what, n.Media, p.Console)
				}
			}
		}
		log := func() string {
			s, err := p.EvalV8(t.Context(), "log.join()")
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		if !c.plays { // it fails before that, and when tried again
			until("fails first", func() bool { return strings.Contains(log(), "error") })
			if _, err := p.EvalV8(t.Context(), `log.length = 0; ""`); err != nil {
				t.Fatal(err)
			}
		}
		p.Click(b.X+24, b.Y+152, nil) // the play button
		if !c.plays {
			until("fails", func() bool { return strings.Contains(log(), "error") })
			if n.Media != nil && n.Media.Playing {
				t.Errorf("%s: failed and still shows that it plays", c.src)
			}
			if s, _ := p.EvalV8(t.Context(), "v.error.code + ' ' + v.paused"); s != "4 true" {
				t.Errorf("%s: %s", c.src, s)
			}
			_ = p.Close()
			continue
		}
		until("plays", func() bool { return n.Media != nil && n.Media.Playing && n.Media.At > 0 && n.Media.Length > 3.9 })
		if _, err := p.EvalV8(t.Context(), "v.currentTime = 2.5"); err != nil {
			t.Fatal(err)
		}
		until("seeks", func() bool { return n.Media.At >= 2.5 && strings.Contains(log(), "seeked") })
		p.Click(b.X+24, b.Y+152, nil) // the play button
		until("pauses", func() bool { return !n.Media.Playing })
		_ = p.Close()
	}
}
