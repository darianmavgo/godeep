package gomiumgio

import (
	"image/color"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// Paint flashing and layout shift regions, over the page in the window: they appear and fade.
func TestToolsFlashes(t *testing.T) {
	const doc = `data:text/html,<body style="margin:0"><div id="grows"></div><div id="box" style="width:200px;height:100px;background:rgb(200,100,50)"></div>`
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), doc)
	tab := r.win.tab()
	frames := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	ask := func(what string) {
		r.toolsRun(`(async () => {
			const D = await import("devtools://devtools/bundled/core/sdk/sdk.js");
			await D.TargetManager.TargetManager.instance().primaryPageTarget().overlayAgent().` + what + `;
		})(); 0`)
		frames(40)
	}
	at := func(x, y int) color.NRGBA {
		return color.NRGBAModel.Convert(shot(t, r.win, "flash", r.size).At(tab.viewX+x, tab.viewY+y)).(color.NRGBA)
	}
	// becomes waits until the pixel is as is says, the last color seen is for the message
	becomes := func(what string, x, y int, is func(c color.NRGBA) bool) {
		t.Helper()
		var c color.NRGBA
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); frames(1) {
			if c = at(x, y); is(c) {
				return
			}
		}
		t.Errorf("%s: it is %v", what, c)
	}
	ask(`invoke_setShowPaintRects({result: true})`)
	r.eval(`box.style.background = "rgb(100,100,200)"; 0`)
	becomes("painted again, the box is green at its edge", 50, 100, func(c color.NRGBA) bool { return c.G > 150 && c.R < 60 })
	becomes("in it a little", 50, 50, func(c color.NRGBA) bool { return c.G > 102 && c.R < 98 })
	becomes("later the box has its color", 50, 50, func(c color.NRGBA) bool { return c == color.NRGBA{100, 100, 200, 255} })
	ask(`invoke_setShowPaintRects({result: false})`)
	ask(`invoke_setShowLayoutShiftRegions({result: true})`)
	r.eval(`grows.style.height = "50px"; 0`)
	becomes("where the box was it is blue", 50, 20, func(c color.NRGBA) bool { return c.B > 252 && c.R < 240 && c.R == c.G })
	becomes("later it is white", 50, 20, func(c color.NRGBA) bool { return c == color.NRGBA{255, 255, 255, 255} })
}
