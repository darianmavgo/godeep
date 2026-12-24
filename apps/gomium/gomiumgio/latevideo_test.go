package gomiumgio

import (
	"encoding/base64"
	"hash/crc32"
	"image"
	"image/color"
	"os"
	"testing"
	"time"

	"gioui.org/cpurender"
)

// A video goes on in the window while the page's scripts run, below the
// controls that the page has over it, and scrolls with the page.
func TestVideoGoesOnWhileAScriptRuns(t *testing.T) {
	waitLikeTheWindow(t)
	film, err := os.ReadFile("../../../pkg/web/content/testdata/pictures-av1.mp4")
	if err != nil {
		t.Fatal(err)
	}
	page := writeHTML(t, "film.html", `<!doctype html><title>film</title><body style="margin:0"><div style="position:relative;height:270px">
		<video id=v muted style="position:absolute;width:480px;height:270px"></video><div style="position:absolute;left:0;bottom:0;width:480px;height:40px;background:#0a0b0c"></div></div><div style="height:3000px"></div>
		<script>const ms = new MediaSource(); v.src = URL.createObjectURL(ms);
		ms.onsourceopen = () => ms.addSourceBuffer('video/mp4; codecs="av01.0.00M.08"').appendBuffer(Uint8Array.from(atob("`+base64.StdEncoding.EncodeToString(film)+`"), (c) => c.charCodeAt(0)));
		v.play();
		window.busy=()=>setTimeout(()=>{const t=Date.now();while(Date.now()-t<800);document.title="after "+v.getVideoPlaybackQuality().droppedVideoFrames},0)</script>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	var cr cpurender.Renderer
	run := func() { r.frame(16*time.Millisecond, w.webView); time.Sleep(5 * time.Millisecond) }
	at := func() string {
		s, _ := w.WebPage().EvalConsole(`v.currentTime > 0.5`)
		return s
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		run()
		if w.takeBack(-1); at() == "true" {
			break
		}
	}
	if _, err := w.WebPage().EvalConsole(`busy()`); err != nil {
		t.Fatal(err)
	}
	pictures, bar := map[uint32]bool{}, color.RGBA{10, 11, 12, 255}
	begun := time.Time{}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && w.title() == "film"; {
		run()
		a := w.web.away
		if a == nil || len(a.videos) != 1 || a.videoOps == nil || a.videoOps[0].Size() == (image.Point{}) {
			continue
		}
		if begun.IsZero() {
			begun = time.Now()
		}
		if w.web.scrollY == 0 && time.Since(begun) > 300*time.Millisecond {
			w.web.scrollY = 50
			continue
		}
		top := int(w.web.scrollY)
		cr.Render(img, &r.ops)
		if c := img.RGBAAt(100, 250-top); c != bar {
			t.Fatalf("the bar over the video is %v, scrolled to %d", c, top)
		}
		var row []byte
		for x := range 480 {
			c := img.RGBAAt(x, 100-top)
			row = append(row, c.R, c.G, c.B)
		}
		pictures[crc32.ChecksumIEEE(row)] = true
	}
	if len(pictures) < 15 {
		t.Errorf("%d pictures while the script ran", len(pictures))
	}
	t.Log(len(pictures), "pictures;", w.title())
	for range 5 {
		run()
		w.takeBack(-1)
	}
	if v := w.WebPage().LateVideos(); len(v) != 1 {
		t.Errorf("%d videos go on after it", len(v))
	}
}
