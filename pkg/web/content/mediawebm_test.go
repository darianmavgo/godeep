package content

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/webm"
)

func webmBuffer() (*mediaPlayer, *mediaBuffer) {
	pl := testPlayer(nil, nil)
	pl.duration = -1
	b := &mediaBuffer{pl: pl, webm: webm.NewDemuxer(nil, 0)}
	pl.bufs = []*mediaBuffer{b}
	return pl, b
}

// However a stream is cut, the buffers get the samples of the whole file.
func TestAppendWebM(t *testing.T) {
	for name, file := range map[string][]byte{"file": beepWebM, "live": liveWebM} {
		st := openStream(t, file)
		st.play(st.tracks())
		all, err := readAll(st)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range []int{len(file), 5000, 701, 7} {
			pl, b := webmBuffer()
			for at := 0; at < len(file); at += step {
				if err := b.append(file[at:min(at+step, len(file))]); err != nil {
					t.Fatal(err)
				}
			}
			if b.mate == nil || len(pl.bufs) != 2 || len(b.samples)+len(b.mate.samples) != len(all) {
				t.Fatalf("%s by %d: %d pictures of %d samples", name, step, len(b.samples), len(all))
			}
			for _, b := range pl.bufs {
				if r := b.buffered(); len(r) != 2 || r[0] > 10*time.Millisecond || (r[1]-4*time.Second).Abs() > 50*time.Millisecond {
					t.Errorf("%s by %d: buffered %v", name, step, r)
				}
				for i, s := range b.samples[1:] {
					if p := b.samples[i]; p.end != s.decode || s.track != b.track {
						t.Fatalf("%s by %d: %v to %v, then %v", name, step, p.decode, p.end, s.decode)
					}
				}
			}
			if name == "file" && pl.duration < 4*time.Second || name == "live" && pl.duration != forever {
				t.Errorf("%s: %v long", name, pl.duration)
			}
		}
	}

	// Again and later: nothing is there twice, and offsets move both streams.
	pl, b := webmBuffer()
	for range 2 {
		if err := b.append(beepWebM); err != nil {
			t.Fatal(err)
		}
	}
	n := len(b.samples)
	b.offset, b.mate.offset = 4*time.Second, 4*time.Second
	if err := b.append(beepWebM); err != nil {
		t.Fatal(err)
	}
	if r := pl.buffered(); n != 120 || len(b.samples) != 2*n || len(r) != 2 || r[1] < 7900*time.Millisecond {
		t.Errorf("%d pictures, then %d; buffered %v", n, len(b.samples), r)
	}
	_, b = webmBuffer()
	if err := b.append([]byte("<html>")); err == nil {
		t.Error("a page is taken for WebM")
	}
}

// A page streams WebM with both picture and sound, as one stream and as two.
func TestMediaSourceWebM(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", strings.Replace(`<video id=v muted width=160 height=90></video><script>
		const file = Uint8Array.from(atob("FILE"), (c) => c.charCodeAt(0)), v = document.getElementById("v");
		let said = "", sb;
		const ms = new MediaSource(), type = 'video/webm; codecs="av01.0.00M.08, opus"';
		if (!MediaSource.isTypeSupported(type) || MediaSource.isTypeSupported('audio/ogg; codecs="opus"')) said = "types";
		v.addEventListener("error", () => { said = v.error.message; });
		ms.addEventListener("sourceopen", () => {
			sb = ms.addSourceBuffer(type);
			let at = 0;
			sb.addEventListener("updateend", () => {
				if (at < file.length) sb.appendBuffer(file.subarray(at, at += 9000));
				else if (ms.readyState === "open") ms.endOfStream();
			});
			sb.appendBuffer(file.subarray(0, at = 9000));
		});
		v.src = URL.createObjectURL(ms);
		v.play();
	</script>`, "FILE", base64.StdEncoding.EncodeToString(beepWebM), 1), Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	until := func(js string) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			p.Tick()
			got, err := p.EvalV8(t.Context(), "String("+js+")")
			if err != nil {
				t.Fatal(err)
			}
			if got == "true" {
				return
			}
			if time.Now().After(end) {
				state, _ := p.EvalV8(t.Context(), `said + " at " + v.currentTime + " of " + v.duration + ", readyState " + v.readyState`)
				t.Fatalf("%s: %s", js, state)
			}
		}
	}
	until(`v.currentTime > 0.3 && v.videoWidth === 160 && v.getVideoPlaybackQuality().totalVideoFrames > 3`)
	until(`sb.buffered.length === 1 && sb.buffered.end(0) > 3.9 && ms.readyState === "ended"`)
	if _, err := p.EvalV8(t.Context(), `v.currentTime = 3.5; ""`); err != nil {
		t.Fatal(err)
	}
	until(`v.ended && said === ""`)
	if im, ok := p.picture(p.Doc.ByID("v")).(*mediaPicture); !ok || im.frame.Pix[0] < 200 {
		t.Error("no picture")
	}
	if n := len(p.mediaEls.players); n != 1 {
		t.Error(fmt.Sprint(n, " players"))
	}
}

func FuzzAppendWebM(f *testing.F) {
	f.Add(beepWebM, 5000)
	f.Add(liveWebM, 3000)
	f.Fuzz(func(t *testing.T, file []byte, step int) {
		_, b := webmBuffer()
		step = max(1+len(file)/50, step)
		for at := 0; at < len(file); at += step {
			if b.append(file[at:min(at+step, len(file))]) != nil {
				return
			}
		}
	})
}
