package content

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/puremedia/yuv"
)

// With Options.NoVP9 a page is told not to stream VP9, but it can play it: the
// hardware decoder isn't asked.
func TestNoVP9(t *testing.T) {
	film, err := os.ReadFile("../../../apps/sh/testdata/beep.webm") // VP9 with Opus
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/film.webm":
			http.ServeContent(w, r, "film.webm", time.Time{}, bytes.NewReader(film))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(page9))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: withAAC(), WallClock: true, NoVP9: true,
		VideoDecoder: func(track *mp4.Track, _ func(*yuv.Image) error) (VideoDecoder, error) {
			t.Errorf("a decoder was asked for, for %s", track.Codec)
			return nil, os.ErrInvalid
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "types false,probably,false,true,true;decodingInfo false true;add NotSupportedError;change NotSupportedError;file 1280x720;streamed error"
	got := ""
	for end := time.Now().Add(15 * time.Second); got != want && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		v, err := p.EvalV8(t.Context(), `[said.types, said.info, said.add, said.change, said.file, said.streamed].join(";")`)
		if err != nil {
			t.Fatal(err)
		}
		got = v
	}
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Where the hardware decoder isn't to have VP9, a mode without H.264 offers it
// all the same, and software decodes it.
func TestVP9InSoftwareWithoutH264(t *testing.T) {
	film, err := os.ReadFile("../../../apps/sh/testdata/beep.webm")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/film.webm" {
			http.ServeContent(w, r, "film.webm", time.Time{}, bytes.NewReader(film))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<video id=v src=/film.webm></video><script>
			const said = { can: MediaSource.isTypeSupported('video/webm; codecs="vp9"') + "," + MediaSource.isTypeSupported('video/mp4; codecs="avc1.64002a"') };
			v.play().catch(() => {});</script>`))
	}))
	defer srv.Close()
	m, err := mode.Builtin().Mode("chromium162", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	f := fetch.New()
	f.SetMode(m)
	var mu sync.Mutex
	log := ""
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: f, WallClock: true, NoVP9: true,
		MediaLog: func(s string) { mu.Lock(); log += s + "\n"; mu.Unlock() },
		VideoDecoder: func(track *mp4.Track, _ func(*yuv.Image) error) (VideoDecoder, error) {
			t.Errorf("a decoder was asked for, for %s", track.Codec)
			return nil, os.ErrInvalid
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	said := func() string { mu.Lock(); defer mu.Unlock(); return log }
	for end := time.Now().Add(15 * time.Second); !strings.Contains(said(), "decodes") && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	if !strings.Contains(said(), "decodes vp09 in software") {
		t.Errorf("the log:\n%s", said())
	}
	if can, err := p.EvalV8(t.Context(), "said.can"); err != nil || can != "true,false" {
		t.Errorf("VP9 and H.264: %s, %v", can, err)
	}
}

const page9 = `<video id=v></video><video id=w></video><script>
const said = {}, can = (t) => MediaSource.isTypeSupported(t), vp9 = 'video/webm; codecs="vp9"', opus = 'audio/webm; codecs="opus"';
said.types = "types " + [can('video/webm; codecs="vp09.00.51.08"; width=1920; height=1080'), v.canPlayType(vp9), can('video/webm; codecs="vp9, opus"'), can(opus), can('video/mp4; codecs="avc1.64002a"; width=1920; height=1080; framerate=60')].join();
const info = (contentType) => navigator.mediaCapabilities.decodingInfo({ type: "media-source", video: { contentType, width: 1920, height: 1080, bitrate: 4e6, framerate: 60 } });
Promise.all([info(vp9), info('video/mp4; codecs="avc1.64002a"')]).then((a) => { said.info = "decodingInfo " + a.map((x) => x.supported).join(" "); });
v.onerror = () => { said.file = "file " + v.error.code; };
v.ontimeupdate = () => { if (v.getVideoPlaybackQuality().totalVideoFrames > 3) said.file = "file " + v.videoWidth + "x" + v.videoHeight; };
v.src = "/film.webm"; v.play().catch(() => {});
const ms = new MediaSource();
ms.onsourceopen = () => {
	try { ms.addSourceBuffer(vp9); } catch (e) { said.add = "add " + e.name; }
	const b = ms.addSourceBuffer(opus);
	try { b.changeType(vp9); } catch (e) { said.change = "change " + e.name; }
	w.onerror = () => { said.streamed = "streamed error"; };
	fetch("/film.webm").then((r) => r.arrayBuffer()).then((d) => { b.appendBuffer(d); w.play().catch(() => {}); });
};
w.src = URL.createObjectURL(ms);
</script>`
