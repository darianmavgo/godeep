package content

import (
	_ "embed"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// Two clusters of the web-platform-tests' media-source/webm/test.webm, whose
// pictures begin 112 ms after its sound.
//
//go:embed testdata/late.webm
var lateWebM []byte

// The pictures of a segment that is cut in two come with its second part. The
// range begins with the segment all the same. And a seek to the end of what
// there is goes on when more is added there, whose pictures begin late.
func TestMediaInParts(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<script>
		const bytes = Uint8Array.from(atob("`+base64.StdEncoding.EncodeToString(lateWebM)+`"), (c) => c.charCodeAt(0));
		globalThis.out = [];
		const until = async (f) => { for (let i = 0; i < 400 && !f(); i++) await new Promise((r) => setTimeout(r, 10)); return !!f(); };
		(async () => {
			const v = document.createElement("video"), ms = new MediaSource();
			v.muted = true; v.src = URL.createObjectURL(ms);
			await new Promise((r) => ms.onsourceopen = r);
			const b = ms.addSourceBuffer('video/webm; codecs="vp8, vorbis"');
			const add = (x) => new Promise((r) => { b.addEventListener("updateend", r, { once: true }); b.appendBuffer(x); });
			await add(bytes.subarray(0, 17000)); await add(bytes.subarray(17000));
			out.push(b.buffered.length, b.buffered.start(0), await until(() => v.readyState >= 2));
			await new Promise((r) => { b.addEventListener("updateend", r, { once: true }); b.remove(1, Infinity); });
			ms.duration = b.buffered.end(0); v.currentTime = ms.duration;
			await until(() => v.readyState < 2);
			b.timestampOffset = ms.duration;
			await add(bytes);
			out.push(await until(() => !v.seeking), "done");
		})().catch((e) => out.push(String(e), "done"));
	</script>`, Options{Fetcher: withAAC(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "done"); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		got, _ = p.EvalV8(t.Context(), "out.join()")
	}
	if got != "1,0,true,true,done" {
		t.Error(got)
	}
}
