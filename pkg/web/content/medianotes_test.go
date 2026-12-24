package content

import (
	"context"
	_ "embed"
	"encoding/base64"
	"strings"
	"sync"
	"testing"
	"time"
)

// Four seconds of ffmpeg's testsrc2 as AV1, 160x90, a key picture and a
// fragment every second.
//
//go:embed testdata/pictures-av1.mp4
var picturesAV1 []byte

// Each step of a stream's playback is told, without the address, and the
// player ends with its page.
func TestMediaNotes(t *testing.T) {
	var mu sync.Mutex
	var notes []string
	told := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(notes, "\n")
	}
	running := sync.WaitGroup{}
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/watch?v=secret", `<video id=v width=160 height=90 muted></video><script>
		const v = document.getElementById("v"), ms = new MediaSource();
		MediaSource.isTypeSupported('video/mp4; codecs="av99"');
		ms.onsourceopen = () => {
			const b = ms.addSourceBuffer('video/mp4; codecs="av01.0.00M.08"');
			ms.duration = 9;
			b.appendBuffer(Uint8Array.from(atob("`+base64.StdEncoding.EncodeToString(picturesAV1)+`"), (c) => c.charCodeAt(0)));
			b.onupdateend = () => { v.currentTime = 3.5; v.play(); };
		};
		v.src = URL.createObjectURL(ms);
	</script>`, Options{Fetcher: withAAC(), WallClock: true, MediaLog: func(s string) {
		mu.Lock()
		notes = append(notes, s)
		mu.Unlock()
	}, Spawn: func(fn func(context.Context)) {
		running.Add(1)
		go func() { defer running.Done(); fn(t.Context()) }()
	}})
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !strings.Contains(told(), "stalled"); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	rest := told()
	for _, want := range []string{`can't play "video/mp4; codecs=\"av99\""`, "opened", `format "video/mp4; codecs=\"av01.0.00m.08\""`, "append of", "seek to 3.5", "playing at 3.5", "stalled at"} {
		_, after, ok := strings.Cut(rest, want)
		if !ok {
			t.Errorf("no %q, in this order, in\n%s", want, told())
			continue
		}
		rest = after
	}
	if !strings.Contains(told(), "first picture: 160x90") {
		t.Error("no first picture")
	}
	if strings.Contains(told(), "secret") || strings.Contains(told(), "example.com") {
		t.Errorf("the notes have an address:\n%s", told())
	}
	p.Close()
	ended := make(chan struct{})
	go func() { running.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("something of the page still runs after its end")
	}
}

// What a player that a script drives can rely on before there is anything to
// play, and between two videos: the answers are Chrome's.
func TestMediaBeforeSource(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<video id=v muted></video><script>
		const v = document.getElementById("v"), bytes = Uint8Array.from(atob("`+base64.StdEncoding.EncodeToString(picturesAV1)+`"), (c) => c.charCodeAt(0));
		const log = [], wait = (ms) => new Promise((ok) => setTimeout(ok, ms));
		for (const t of ["play", "waiting", "playing", "pause", "abort", "emptied", "durationchange", "seeking", "seeked"]) v.addEventListener(t, () => log.push(t));
		const told = () => log.splice(0).join(" ");
		const source = (fill) => { const ms = new MediaSource(); ms.onsourceopen = () => {
			ms.duration = 4;
			const b = ms.addSourceBuffer('video/mp4; codecs="av01.0.00M.08"');
			if (fill) b.appendBuffer(bytes);
		}; return ms; };
		globalThis.out = {};
		(async () => {
			let end = "waits";
			v.play().then(() => end = "plays", (e) => end = e.name);
			out.early = [v.paused, v.networkState]; await wait(20); out.earlyEvents = told();
			v.pause(); await wait(20); out.paused = [v.paused, end, told()];

			v.currentTime = 2; out.start = v.currentTime;
			end = "waits"; v.play().then(() => end = "plays", (e) => end = e.name);
			const first = source(true); // its address is known to be gone at once, before any wait ends
			v.src = URL.createObjectURL(first); URL.revokeObjectURL(v.src);
			while (end === "waits") await wait(10);
			out.plays = [end, v.paused, v.currentTime >= 2 && v.currentTime < 3, told()];

			v.playbackRate = 2; v.removeAttribute("src"); v.load(); await wait(20);
			out.left = [v.getAttribute("src"), v.src, v.networkState, v.readyState, first.readyState, v.paused, v.playbackRate, v.currentTime, told()];

			const second = source(false); v.src = URL.createObjectURL(second); await wait(200);
			v.currentTime = 1;
			out.empty = [v.duration, v.seekable.length, v.seekable.end(0), v.readyState, v.seeking, v.currentTime, String(v.buffered), told()];
			out.done = true;
		})().catch((e) => { out.error = String(e); out.done = true; });
	</script>`, Options{Fetcher: withAAC(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		if done, _ := p.EvalV8(t.Context(), "out.done"); done == "true" {
			break
		}
	}
	for _, c := range [][2]string{
		{"early", "false,3"}, {"earlyEvents", "play waiting"}, {"paused", "true,AbortError,pause"},
		{"start", "2"}, {"plays", "AbortError,true,true,emptied"},
		{"left", ",,0,0,closed,true,1,2,emptied"},
		{"empty", "4,1,4,0,false,1,[object TimeRanges],durationchange"}, {"error", ""},
	} {
		got, err := p.EvalV8(t.Context(), `String(out.`+c[0]+` ?? "")`)
		if err != nil || got != c[1] {
			t.Errorf("%s: %v %v, want %s", c[0], got, err, c[1])
		}
	}
}

// The same in WebM, 80x46.
//
//go:embed testdata/pictures-av1.webm
var picturesWebM []byte

// A stream that goes on in another container and size, and a seek: the
// events are Chrome's, in its order.
func TestMediaChangeType(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<video id=v muted></video><script>
		const v = document.getElementById("v"), bytes = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
		const log = [], next = (o, t) => new Promise((ok) => o.addEventListener(t, ok, { once: true }));
		for (const t of ["play", "waiting", "playing", "resize", "loadedmetadata", "loadeddata", "canplay", "seeking", "seeked", "canplaythrough", "error", "ended"]) v.addEventListener(t, () => log.push(t));
		const told = () => log.splice(0).join(" "), size = () => v.videoWidth + "x" + v.videoHeight;
		globalThis.out = {};
		(async () => {
			const ms = new MediaSource(); v.src = URL.createObjectURL(ms); await next(ms, "sourceopen");
			const b = ms.addSourceBuffer('video/mp4; codecs="av01.0.00M.08"');
			ms.duration = 8;
			v.play(); b.appendBuffer(bytes("`+b64(picturesAV1)+`")); await next(v, "canplaythrough");
			out.first = [size(), told()];
			b.changeType('video/webm; codecs="av01.0.00M.08"');
			b.timestampOffset = 4; b.appendBuffer(bytes("`+b64(picturesWebM)+`")); await next(b, "updateend");
			out.has = [b.buffered.length, Math.round(b.buffered.end(0)), size()];
			v.currentTime = 3.8; await next(v, "canplaythrough");
			out.seek = [size(), told()];
			await next(v, "resize");
			out.later = [size(), v.currentTime >= 3.95 && v.currentTime < 4.5, told()];
			v.currentTime = 7.8; await next(v, "seeked"); told(); ms.endOfStream(); await next(v, "ended");
			out.end = [told(), v.error];
			out.done = true;
		})().catch((e) => { out.error = String(e); out.done = true; });
	</script>`, Options{Fetcher: withAAC(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		if done, _ := p.EvalV8(t.Context(), "out.done"); done == "true" {
			break
		}
	}
	for _, c := range [][2]string{
		{"first", "160x90,play waiting resize loadedmetadata loadeddata canplay playing canplaythrough"},
		{"has", "1,8,160x90"}, {"seek", "160x90,seeking waiting seeked canplay playing canplaythrough"},
		{"later", "80x46,true,resize"}, {"end", "canplay playing canplaythrough ended,"}, {"error", ""},
	} {
		got, err := p.EvalV8(t.Context(), `String(out.`+c[0]+` ?? "")`)
		if err != nil || got != c[1] {
			t.Errorf("%s: %v %v, want %s", c[0], got, err, c[1])
		}
	}
}

// A new picture of a video has only the video painted again, whether it is a
// box of its own or in a line of text.
func TestVideoPaintsItself(t *testing.T) {
	for _, style := range []string{"", "display:block", "position:absolute"} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<body style="margin:0"><p>Text</p><video id=v muted style="width:160px;height:90px;`+style+`"></video><script>
			const ms = new MediaSource(), v = document.getElementById("v"); v.src = URL.createObjectURL(ms);
			ms.onsourceopen = () => ms.addSourceBuffer('video/mp4; codecs="av01.0.00M.08"').appendBuffer(Uint8Array.from(atob("`+base64.StdEncoding.EncodeToString(picturesAV1)+`"), (c) => c.charCodeAt(0)));
			v.play();
		</script>`, Options{Fetcher: withAAC(), WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		p.ShowMotion()
		p.LayoutBox(400, nil)
		alone := 0
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && alone < 5; time.Sleep(2 * time.Millisecond) {
			dirty, _, _ := p.Tick()
			p.LayoutBox(400, nil)
			if parts := p.TakeMoved(); !dirty && len(parts) == 1 {
				if s := parts[0].Size(); s.X < 160 || s.X > 164 || s.Y < 90 || s.Y > 94 {
					t.Fatalf("%q: painted %v", style, parts)
				}
				alone++
			}
		}
		if alone < 5 {
			t.Errorf("%q: %d pictures painted alone", style, alone)
		}
		_ = p.Close()
	}
}
