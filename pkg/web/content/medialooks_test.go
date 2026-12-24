package content

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// What :playing, :paused, :seeking, :buffering and :muted say of a video, at
// once for a script and in the styles; and what a load takes back.
func TestMediaLooks(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", strings.ReplaceAll(`<style>
		video { margin-left: 1px } video:playing { margin-left: 2px } video:muted { margin-top: 3px } p:paused, p:muted { margin-left: 9px }
	</style><video id=v width=160 height=90 muted></video><p id=p>text</p><script>
		const v = document.getElementById("v"), log = [];
		const all = ["playing", "paused", "seeking", "buffering", "stalled", "muted", "volume-locked"];
		const is = () => all.filter((s) => v.matches(":" + s)).join();
		const put = (s) => log.push(s + " " + is() + " " + getComputedStyle(v).marginLeft + " " + getComputedStyle(v).marginTop);
		const next = (t, type) => new Promise((ok) => t.addEventListener(type, ok, { once: true }));
		(async () => {
			put("new");
			v.muted = false; put("heard");
			v.muted = true; put("muted");
			v.src = "data:video/mp4;base64,VIDEO";
			await next(v, "loadeddata"); put("loaded");
			const going = v.play(); put("play");
			await going; put("plays");
			v.currentTime = 2; log.push("seek " + v.matches(":seeking"));
			await next(v, "seeked"); log.push("seeked " + v.matches(":seeking"));
			v.pause(); put("pause");
			v.srcObject = new MediaStream();
			await new Promise((ok) => setTimeout(ok, 5));
			log.push("stream [" + v.currentSrc + "]");
			v.srcObject = null; v.removeAttribute("src");
			const s = document.createElement("source"), seen = [];
			v.onloadstart = s.onerror = (e) => { seen.push(e.type); if (seen.length === 1) v.load(); if (seen.length === 3) log.push(seen.join()); };
			v.appendChild(s);
			await next(s, "error");
			log.push(getComputedStyle(document.getElementById("p")).marginLeft, "end");
		})().catch((e) => log.push("" + e, "end"));
	</script>`, "VIDEO", base64.StdEncoding.EncodeToString(picturesAV1)), Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "end"); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		v, err := p.EvalV8(t.Context(), `log.join("\n")`)
		if err != nil {
			t.Fatal(err)
		}
		got = v
	}
	if want := `new paused,muted 1px 3px
heard paused 1px 0px
muted paused,muted 1px 3px
loaded paused,muted 1px 3px
play playing,muted 2px 3px
plays playing,muted 2px 3px
seek true
seeked false
pause paused,muted 1px 3px
stream []
loadstart,loadstart,error
0px
end`; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
