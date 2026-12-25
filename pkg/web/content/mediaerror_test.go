package content

import (
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// mediaPage opens html at a server of its own that has the files in testdata,
// and others made of them; until waits for what js says.
func mediaPage(t *testing.T, html string, files map[string][]byte) (p *Page, until func(js string)) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		b, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/", html, Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, func(js string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			p.Tick()
			got, err := p.EvalV8(t.Context(), "String("+js+")")
			if err != nil {
				t.Fatal(err)
			}
			if got == "true" {
				return
			}
			if time.Now().After(end) {
				log, _ := p.EvalV8(t.Context(), `L.join(" | ")`)
				t.Fatalf("%s: %s", js, log)
			}
		}
	}
}

func mediaData(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// What scripts get to know of a file that can't be played, as Chromium 162
// says it.
func TestMediaErrors(t *testing.T) {
	p, until := mediaPage(t, `<!doctype html><body><script>
const L = [];
for (const src of ["/none.mp4", "/text.mp4", "/empty.mp4", "/index.mp4", "", "http://[", "data:text/plain,hi"]) {
	const v = document.createElement("video"); v.muted = true;
	let said = "";
	v.onerror = () => { said += "error " + v.paused; };
	v.onpause = () => { const e = v.error; L.push([src, e.code, e.message, Object.keys(e).length, said, v.paused].join()); };
	v.setAttribute("src", src);
	v.play().catch((x) => { said += " " + x.name + ": " + x.message; });
}
</script>`, map[string][]byte{"text.mp4": []byte(strings.Repeat("no media ", 100)), "empty.mp4": {}, "index.mp4": []byte("\x00\x00\x00\x10ftypisom\x00\x00\x02\x00\x00\x00\x03\x00moov\x00\x00\x00\x6cmvhd")})
	until(`L.length === 7`)
	got, err := p.EvalV8(t.Context(), `L.sort().join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	const (
		after = ",0,error false NotSupportedError: Failed to load because no supported source was found.,true"
		open  = ",4,PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN: FFmpegDemuxer: open context failed" + after
	)
	want := strings.Join([]string{
		",4,MEDIA_ELEMENT_ERROR: Empty src attribute" + after,
		"/empty.mp4" + open,
		"/index.mp4,4,PipelineStatus::DEMUXER_ERROR_NO_SUPPORTED_STREAMS: FFmpegDemuxer: no supported streams" + after,
		"/none.mp4,4,MEDIA_ELEMENT_ERROR: Format error" + after,
		"/text.mp4" + open,
		"data:text/plain,hi,4,MEDIA_ELEMENT_ERROR: Unable to load URL due to content type" + after,
		"http://[,4,MEDIA_ELEMENT_ERROR: Media load rejected by URL safety check" + after,
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	evals(t, p, [][2]string{{`(() => { try { new MediaError(4, "x"); return "made"; } catch (e) { return e.message; } })()`, "Failed to construct 'MediaError': Illegal constructor"},
		{`MediaError.MEDIA_ERR_DECODE + " " + MediaError.prototype.MEDIA_ERR_DECODE`, "3 3"}})
}

// That a page asked for playing holds for the source after one that fails.
func TestPlayGoesToNextSource(t *testing.T) {
	_, until := mediaPage(t, `<!doctype html><video id=v muted><source src=none.webm><source src=text.webm><source src=beep.webm type=video/webm></video><script>
const L = [], v = document.getElementById("v");
v.play().then(() => L.push("plays"), (e) => L.push(e.message));
</script>`, map[string][]byte{"text.webm": []byte("no media"), "beep.webm": mediaData(t, "beep.webm")})
	until(`L.join() === "plays" && !v.paused && v.currentTime > 0.1`)
}

// Files that are cut off play until their end, as far as time goes, and an
// address can name a part.
func TestCutMediaPlays(t *testing.T) {
	webm, mp3 := mediaData(t, "beep.webm"), mediaData(t, "beep.mp3")
	_, until := mediaPage(t, `<!doctype html><video id=a muted src=cut.webm></video><video id=b muted src=cut.mp3></video><video id=c muted src="beep.webm#t=1,1.2"></video><script>
const L = [], a = document.getElementById("a"), b = document.getElementById("b"), c = document.getElementById("c");
for (const v of [a, b, c]) v.onerror = () => L.push(v.id + v.error.message);
b.onresize = () => L.push("resize");
c.onpause = () => L.push("part " + (c.currentTime > 1.1 && c.currentTime < 2 && !c.ended));
for (const v of [a, b, c]) v.play().catch((e) => L.push(e.message));
</script>`, map[string][]byte{"cut.webm": webm[:len(webm)*2/3], "cut.mp3": mp3[:len(mp3)*2/3], "beep.webm": webm})
	until(`a.currentTime > 0.2 && a.duration > 3.9 && b.currentTime > 0.2 && c.paused && L.sort().join() === "part true,resize"`)
	until(`(a.pause(), a.currentTime = 100, a.duration - a.currentTime < 0.01)`)
}

// Damaged files are refused or play in part; nothing panics.
func TestDamagedMedia(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.com/", "<p>", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	r := rand.New(rand.NewSource(1))
	for _, name := range []string{"beep.webm", "beep.mp3", "beep.ogg", "beep.wav", "beep-mp3.mp4", "pictures-av1.mp4", "pictures-av1.webm", "sfx-flac.mp4", "six.ogg", "vp8.webm", "white.mp4"} {
		whole := mediaData(t, name)
		opened := 0
		for i := range 60 {
			b := append([]byte(nil), whole...)
			if i%2 == 0 {
				b = b[:r.Intn(len(b))]
			}
			for range i / 6 {
				if len(b) > 0 {
					b[r.Intn(min(len(b), 1+r.Intn(len(b))))] = byte(r.Intn(256))
				}
			}
			pl := testPlayer(nil, nil)
			pl.page = p
			if len(b) > 0 && pl.file(b) == nil {
				opened++
				_ = pl.buffered()
			}
		}
		if opened == 0 {
			t.Errorf("%s: no damaged copy opens", name)
		}
	}
}

// A full SourceBuffer says so with an error of the class that has quotas.
func TestFullSourceBuffer(t *testing.T) {
	_, until := mediaPage(t, `<!doctype html><audio id=a></audio><script>
const L = [], ms = new MediaSource();
ms.onsourceopen = () => {
	const b = ms.addSourceBuffer('audio/webm; codecs="opus"');
	try { b.appendBuffer(new Uint8Array(200 << 20)); L.push("taken"); } catch (e) { L.push([e.constructor === QuotaExceededError, e.name, e.message].join()); }
};
document.getElementById("a").src = URL.createObjectURL(ms);
</script>`, nil)
	until(`L.join() === "true,QuotaExceededError,Failed to execute 'appendBuffer' on 'SourceBuffer': The SourceBuffer is full, and cannot free space to append additional buffers."`)
}

// A video's frame callback comes when its picture can be read.
func TestFrameCallbackHasPicture(t *testing.T) {
	_, until := mediaPage(t, `<!doctype html><video id=v muted></video><script>
const L = [], v = document.getElementById("v");
v.requestVideoFrameCallback(() => { const f = new VideoFrame(v); L.push(v.readyState >= 2, f.codedWidth === v.videoWidth); });
v.src = "/vp8.webm"; v.play();
</script>`, map[string][]byte{"vp8.webm": vp8WebM})
	until(`L.join() === "true,true"`)
}
