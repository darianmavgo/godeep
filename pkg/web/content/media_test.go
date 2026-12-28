package content

import (
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/yuv"
)

func TestMediaType(t *testing.T) {
	soft := &Page{fetcher: withAAC()}
	hard := &Page{fetcher: withAAC(), videoDecoder: func(*mp4.Track, func(*yuv.Image) error) (VideoDecoder, error) { return nil, nil }}
	h264 := &Page{fetcher: withAAC(), videoDecoder: hard.videoDecoder, noVP9: true}
	for _, c := range []struct{ typ, soft, hard string }{
		{`video/mp4`, "maybe", "maybe"},
		{`video/mp4; codecs="av01.0.05M.08"`, "probably", "probably"},
		{`video/mp4; codecs=av01.0.05M.08; width=1280; height=720; framerate=30`, "probably", "probably"},
		{`video/mp4; codecs="av01.0.05M.08"; width=3840`, "", ""},
		{`video/mp4; codecs="av99.0.05M.08"`, "", ""},
		{`video/mp4; codecs="av01"`, "", ""},
		{`video/mp4; codecs="avc1.42001E, mp4a.40.2"`, "maybe", "probably"},
		{`video/mp4; codecs="avc1.4d401e"`, "", "probably"},
		{`video/mp4; codecs="avc1.64002a"; width=1920; height=1080; framerate=60`, "", "probably"},
		{`video/mp4; codecs="avc1.64002a"; width=1080; height=1920; framerate=60`, "", "probably"},
		{`video/mp4; codecs="avc1.64002a"; width=1440; height=1920`, "", ""},
		{`video/mp4; codecs="avc1.640033"; width=1080; height=2160`, "", ""},
		{`video/mp4; codecs="avc1.640033"; width=2560; height=720`, "", ""},
		{`video/mp4; codecs="av01.0.08M.08"; width=1080; height=1920`, "probably", "probably"},
		{`video/mp4; codecs="avc1.4d401e"; experimental=allowed`, "", ""},
		{`video/mp4; codecs="avc1.4d401e"; decode-to-texture=false`, "", "probably"},
		{`audio/mp4; codecs="mp4a.40.2"; channels=2`, "probably", "probably"},
		{`audio/mp4; codecs="mp4a.40.2"; channels=99`, "", ""},
		{`video/webm; codecs="vp9"`, "probably", "probably"},
		{`video/webm; codecs="vp9, opus"`, "probably", "probably"},
		{`video/webm; codecs="vp09.00.51.08.01.01.01.01.00"; width=1920; height=1080; framerate=60`, "probably", "probably"},
		{`video/webm; codecs="vp09.02.51.10.01.09.16.09.00"`, "probably", "probably"},
		{`video/mp4; codecs="vp09.00.10.08"`, "probably", "probably"},
		{`video/mp4; codecs="vp9"`, "", ""},
		{`video/webm; codecs="vp09.01.10.08"`, "probably", "probably"},
		{`video/webm; codecs="vp09.04.10.08"`, "", ""},
		{`video/mp4; codecs="av01.2.31H.12"`, "probably", "probably"},
		{`video/mp4; codecs="av01.0.05m.08"`, "", ""},
		{`video/webm; codecs="VP9"`, "", ""},
		{`video/webm; codecs="Opus"`, "probably", "probably"},
		{`video/webm; codecs="vp09.00.12.08"`, "", ""},
		{`video/webm; codecs="vp09.00.10"`, "", ""},
		{`video/webm; codecs="vp8, vorbis"`, "probably", "probably"},
		{`video/webm; codecs="avc1.4d401e"`, "", ""},
		{`audio/webm; codecs="vorbis"`, "probably", "probably"},
		{`audio/ogg`, "maybe", "maybe"},
		{`audio/ogg; codecs="vorbis"`, "probably", "probably"},
		{`audio/ogg; codecs="flac"`, "probably", "probably"},
		{`audio/ogg; codecs="theora"`, "", ""},
		{`audio/flac`, "probably", "probably"},
		{`audio/flac; codecs="flac"`, "", ""},
		{`audio/mp4; codecs="fLaC"`, "probably", "probably"},
		{`audio/mp4; codecs="FLAC"`, "", ""},
		{`audio/webm; codecs="flac"`, "", ""},
		{`audio/x-matroska; codecs="1"`, "probably", "probably"},
		{`audio/webm; codecs="1"`, "", ""},
		{`audio/webm;codecs=vorbis;test="6"`, "probably", "probably"},
		{`video/webm; codecs = "vp8"; codecs="none"`, "probably", "probably"},
		{`video/webm; codecs="vp8"; tunnelmode=true`, "", ""},
		{`video/x-matroska; codecs="vp9, flac"`, "", ""},
		{`video/x-matroska; codecs="vp8, flac"`, "probably", "probably"},
		{`audio/wav`, "maybe", "maybe"},
		{`audio/wav; codecs="1"`, "probably", "probably"},
		{`audio/webm; codecs=opus`, "probably", "probably"},
		{`video/webm`, "maybe", "maybe"},
		{`audio/mpeg`, "probably", "probably"},
		{``, "", ""},
	} {
		if got := soft.mediaType(c.typ); got != c.soft {
			t.Errorf("%s: %q without a decoder, want %q", c.typ, got, c.soft)
		}
		if got := hard.mediaType(c.typ); got != c.hard {
			t.Errorf("%s: %q with a decoder, want %q", c.typ, got, c.hard)
		}
		// Sites are to stream H.264 where only that is decoded in hardware.
		want := c.hard
		if strings.Contains(c.typ, "vp9") || strings.Contains(c.typ, "vp09") || strings.Contains(c.typ, "av01") {
			want = ""
		}
		if got := h264.streamType(c.typ); got != want {
			t.Errorf("%s: %q to stream without VP9, want %q", c.typ, got, want)
		}
		if got := soft.streamType(c.typ); got != c.soft {
			t.Errorf("%s: %q to stream without a decoder, want %q", c.typ, got, c.soft)
		}
	}
}

// second returns the samples of [from, to) seconds, ten a second and a key
// at each whole one.
func second(from, to int) []mediaSample {
	const step = 100 * time.Millisecond
	var out []mediaSample
	for at := time.Duration(from) * time.Second; at < time.Duration(to)*time.Second; at += step {
		out = append(out, mediaSample{decode: at, show: at, end: at + step, key: at%time.Second == 0, data: make([]byte, 10)})
	}
	return out
}

func testPlayer(video, audio []mediaSample) *mediaPlayer {
	pl := &mediaPlayer{duration: 20 * time.Second, rate: 1}
	pl.wake = sync.NewCond(&pl.mu)
	for i, s := range [][]mediaSample{video, audio} {
		pl.bufs = append(pl.bufs, &mediaBuffer{pl: pl, audio: i == 1, track: &mp4.Track{}, samples: s, size: 10 * len(s)})
	}
	return pl
}

func TestMediaBuffered(t *testing.T) {
	const s = time.Second
	pl := testPlayer(append(second(0, 4), second(8, 12)...), second(2, 10))
	if got, want := pl.buffered(), []time.Duration{2 * s, 4 * s, 8 * s, 10 * s}; !slices.Equal(got, want) {
		t.Errorf("both streams have %v, want %v", got, want)
	}
	for at, want := range map[time.Duration]int{s: 1, 3 * s: 3, 3900 * time.Millisecond: 2, 5 * s: 1, 8 * s: 3} {
		if got := pl.readyAt(at); got != want {
			t.Errorf("readyState at %v is %d, want %d", at, got, want)
		}
	}
	v := pl.bufs[0]
	// Removing [1.5, 2.5) takes the rest of that group of pictures too.
	v.remove(1500*time.Millisecond, 2500*time.Millisecond)
	if got, want := v.buffered(), []time.Duration{0, 1500 * time.Millisecond, 3 * s, 4 * s, 8 * s, 12 * s}; !slices.Equal(got, want) {
		t.Errorf("after a removal: %v, want %v", got, want)
	}
	if v.size != 10*len(v.samples) {
		t.Errorf("size %d for %d samples", v.size, len(v.samples))
	}
	if i := v.keyBefore(3500 * time.Millisecond); i < 0 || v.samples[i].show != 3*s {
		t.Errorf("no key picture at 3s")
	}
	if v.keyBefore(0) != 0 || (&mediaBuffer{}).keyBefore(s) != -1 {
		t.Error("keyBefore at the edges")
	}
}

func TestMediaAppendInPieces(t *testing.T) {
	pl := testPlayer(nil, nil)
	b := pl.bufs[0]
	// A box that is cut anywhere waits for its end, and one we don't know is skipped.
	box := []byte{0, 0, 0, 12, 's', 'i', 'd', 'x', 1, 2, 3, 4}
	for i := range box {
		if err := b.append(box[i : i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if len(b.pending) != 0 {
		t.Errorf("%d bytes left", len(b.pending))
	}
	if b.append([]byte("<html>no video</html>")) == nil {
		t.Error("HTML was taken for a segment")
	}
	if err := b.append(box); err != nil {
		t.Errorf("after a bad segment: %v", err)
	}
}

func TestMediaScripts(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<video id=v></video><script>
		const v = document.getElementById("v"), ms = new MediaSource();
		const u = URL.createObjectURL(ms);
		globalThis.out = [];
		ms.addEventListener("sourceopen", () => {
			const b = ms.addSourceBuffer('video/mp4; codecs="av01.0.05M.08"');
			ms.duration = 12;
			let twice = "";
			b.appendBuffer(new Uint8Array([0, 0, 0, 8, 102, 114, 101, 101]));
			try { b.appendBuffer(new Uint8Array(1)); } catch (e) { twice = e.name; }
			b.addEventListener("updateend", () => { out.push(ms.readyState, ms.duration, b.updating, b.buffered.length, twice, v.paused, v.readyState); });
		});
		v.src = u;
		out.push(ms.readyState, u.startsWith("blob:https://example.com/"), v.src === u, MediaSource.isTypeSupported('video/mp4; codecs="avc1.42001E"'));
	</script>`, Options{Fetcher: withAAC()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for range 50 {
		p.Tick()
	}
	got, err := p.EvalV8(t.Context(), "out.join()")
	if err != nil {
		t.Fatal(err)
	}
	if want := "closed,true,true,false,open,12,false,0,InvalidStateError,true,0"; got != want {
		t.Errorf("got  %v\nwant %v\nwarnings %v", got, want, p.Warnings)
	}
}

func TestMediaSeconds(t *testing.T) {
	if seconds(math.Inf(1)) != forever || seconds(math.NaN()) != 0 || seconds(1.5) != 1500*time.Millisecond || !math.IsInf(length(forever), 1) {
		t.Error("seconds")
	}
}
