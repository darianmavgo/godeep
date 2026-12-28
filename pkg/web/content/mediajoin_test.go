package content

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

// A page adds the same WebM file twice, the second time behind the first: the
// file's length in its header isn't where the video ends.
func TestWebMAddedBehind(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", strings.Replace(`<video id=v muted width=160 height=90></video><script>
		const file = Uint8Array.from(atob("FILE"), (c) => c.charCodeAt(0)), v = document.getElementById("v");
		let sb, n = 0, ended = 0;
		v.addEventListener("ended", () => ended++);
		const ms = new MediaSource();
		ms.addEventListener("sourceopen", () => {
			sb = ms.addSourceBuffer('video/webm; codecs="av01.0.00M.08, opus"');
			sb.addEventListener("updateend", () => {
				if (n++) return;
				sb.timestampOffset = 4;
				sb.appendBuffer(file);
				v.currentTime = 3.5;
				v.play();
			});
			sb.appendBuffer(file);
		});
		v.src = URL.createObjectURL(ms);
	</script>`, "FILE", base64.StdEncoding.EncodeToString(beepWebM), 1), Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(8 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		p.Tick()
		got, err := p.EvalV8(t.Context(), `v.currentTime > 4.5 && v.duration > 7.9 && ended === 0 ? "ok" : v.currentTime + " of " + v.duration + ", ended " + ended`)
		if err != nil {
			t.Fatal(err)
		}
		if got == "ok" {
			break
		}
		if time.Now().After(end) {
			t.Fatal(got)
		}
	}
}

// The picture after the last one is the next to decode, even if the last one
// was thought to be longer.
func TestFollow(t *testing.T) {
	one, two := &mp4.Track{}, &mp4.Track{}
	ms := time.Millisecond
	at := func(tr *mp4.Track, key bool, decode time.Duration) mediaSample {
		return mediaSample{track: tr, key: key, decode: decode, show: decode, end: decode + 34*ms}
	}
	b := &mediaBuffer{samples: []mediaSample{at(one, true, 0), at(one, false, 33*ms), at(two, true, 66*ms), at(two, false, 100*ms), at(two, false, 133*ms), at(one, false, 166*ms), at(one, true, 200*ms)}}
	for _, c := range []struct {
		last  time.Duration
		track *mp4.Track
		i     int
		again bool
	}{
		{0, one, 1, false},
		{33 * ms, one, 2, false}, // its end is 67 ms
		{66 * ms, two, 3, false},
		{100 * ms, one, 2, true}, // two took the place of what one had
		{133 * ms, two, 6, false},
		{200 * ms, one, 7, false},
	} {
		if i, again := b.follow(c.last, c.track); i != c.i || again != c.again {
			t.Errorf("after %v: %d %v, want %d %v", c.last, i, again, c.i, c.again)
		}
	}
}
