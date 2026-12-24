package js_test

import (
	"fmt"
	"strings"
	"testing"
)

// What canvases are painted with, each checked at a few pixels.
func TestCanvasPaints(t *testing.T) {
	p := loadPage(t, 800, 600)
	for _, c := range []struct {
		name, code, want string // want has "x,y: r g b a" of each pixel
	}{
		{"linear gradient", `const g = ctx.createLinearGradient(0, 0, 40, 0); g.addColorStop(0, "#000"); g.addColorStop(1, "#fff");
			ctx.fillStyle = g; ctx.fillRect(0, 0, 40, 30)`, "0,0: 3 3 3 255|20,9: 131 131 131 255"},
		{"gradient in the transform of the fill", `const g = ctx.createLinearGradient(0, 0, 10, 0); g.addColorStop(0.5, "red"); g.addColorStop(0.5, "blue");
			ctx.fillStyle = g; ctx.scale(4, 4); ctx.fillRect(0, 0, 10, 10)`, "19,5: 255 0 0 255|20,5: 0 0 255 255"},
		{"no way along the gradient", `const g = ctx.createLinearGradient(5, 5, 5, 5); g.addColorStop(0, "red");
			ctx.fillStyle = g; ctx.fillRect(0, 0, 40, 30)`, "5,5: 0 0 0 0"},
		{"radial gradient", `const g = ctx.createRadialGradient(20, 15, 5, 20, 15, 10); g.addColorStop(0, "red"); g.addColorStop(1, "lime");
			ctx.fillStyle = g; ctx.fillRect(0, 0, 40, 30)`, "20,15: 255 0 0 255|1,1: 0 255 0 255"},
		{"conic gradient", `const g = ctx.createConicGradient(0, 20, 15); g.addColorStop(0.5, "red"); g.addColorStop(0.5, "lime");
			ctx.fillStyle = g; ctx.fillRect(0, 0, 40, 30)`, "20,25: 255 0 0 255|20,5: 0 255 0 255"},
		{"pattern", `const t = new OffscreenCanvas(2, 1), x = t.getContext("2d"); x.fillStyle = "red"; x.fillRect(0, 0, 1, 1); x.fillStyle = "blue"; x.fillRect(1, 0, 1, 1);
			ctx.fillStyle = ctx.createPattern(t, "repeat-x"); ctx.fillRect(0, 0, 40, 30)`, "0,0: 255 0 0 255|7,0: 0 0 255 255|0,1: 0 0 0 0"},
		{"moved pattern", `const t = new OffscreenCanvas(2, 2); t.getContext("2d").fillRect(0, 0, 1, 2);
			const q = ctx.createPattern(t, ""); q.setTransform({ e: 1 }); ctx.fillStyle = q; ctx.fillRect(0, 0, 40, 30)`, "0,0: 0 0 0 0|1,0: 0 0 0 255"},
		{"shadow", `ctx.shadowColor = "#0f0"; ctx.shadowOffsetX = 10; ctx.fillStyle = "red"; ctx.fillRect(0, 0, 10, 10)`, "5,5: 255 0 0 255|15,5: 0 255 0 255|21,5: 0 0 0 0"},
		{"shadow of what is outside", `ctx.shadowColor = "#0f0"; ctx.shadowOffsetX = 100; ctx.fillRect(-100, 0, 40, 30)`, "20,5: 0 255 0 255"},
		{"shadow of half a color", `ctx.shadowColor = "#0f0"; ctx.shadowOffsetX = 10; ctx.fillStyle = "rgba(255, 0, 0, 0.5)"; ctx.fillRect(0, 0, 10, 10)`, "15,5: 0 255 0 128"},
		{"blurred shadow", `ctx.shadowColor = "#000"; ctx.shadowBlur = 8; ctx.shadowOffsetX = 100; ctx.fillRect(-100, -50, 20, 200)`, "19,15: 0 0 0 140|39,15: 0 0 0 0"},
		{"dashes", `ctx.setLineDash([4, 2]); ctx.lineDashOffset = 1; ctx.lineWidth = 2; ctx.moveTo(0, 5); ctx.lineTo(40, 5); ctx.stroke()`, "2,5: 0 0 0 255|3,5: 0 0 0 0|5,5: 0 0 0 255"},
		{"line in a transform", `ctx.scale(4, 1); ctx.lineWidth = 2; ctx.moveTo(5, 0); ctx.lineTo(5, 30); ctx.stroke()`, "15,5: 0 0 0 0|16,5: 0 0 0 255|23,5: 0 0 0 255|24,5: 0 0 0 0"},
		{"multiply", `ctx.fillStyle = "#808080"; ctx.fillRect(0, 0, 40, 30); ctx.globalCompositeOperation = "multiply"; ctx.fillStyle = "#ff8000"; ctx.fillRect(0, 0, 9, 9)`, "5,5: 128 64 0 255|20,5: 128 128 128 255"},
		{"lighter", `ctx.fillStyle = "#800000"; ctx.fillRect(0, 0, 40, 30); ctx.globalCompositeOperation = "lighter"; ctx.fillStyle = "#c00020"; ctx.fillRect(0, 0, 9, 9)`, "5,5: 255 0 32 255"},
		{"xor", `ctx.fillRect(0, 0, 20, 30); ctx.globalCompositeOperation = "xor"; ctx.fillRect(10, 0, 20, 30)`, "5,5: 0 0 0 255|15,5: 0 0 0 0|25,5: 0 0 0 255"},
		{"copy in a clip", `ctx.fillRect(0, 0, 40, 30); ctx.rect(0, 0, 20, 30); ctx.clip(); ctx.globalCompositeOperation = "copy"; ctx.fillStyle = "red"; ctx.fillRect(0, 0, 10, 30)`, "5,5: 255 0 0 255|15,5: 0 0 0 0|30,5: 0 0 0 255"},
		{"unknown values", `ctx.globalCompositeOperation = "red"; ctx.lineCap = "x"; ctx.miterLimit = 0; ctx.shadowBlur = -1;
			ctx.fillStyle = ctx.globalCompositeOperation + ctx.lineCap + ctx.miterLimit + ctx.shadowBlur === "source-overbutt100" ? "lime" : "red"; ctx.fillRect(0, 0, 9, 9)`, "5,5: 0 255 0 255"},
		{"save and restore", `ctx.save(); ctx.shadowOffsetX = 5; ctx.shadowColor = "red"; ctx.lineCap = "round"; ctx.setLineDash([1]); ctx.restore();
			ctx.fillStyle = ctx.shadowOffsetX + ctx.lineCap + ctx.getLineDash().length === "0butt0" ? "lime" : "red"; ctx.fillRect(0, 0, 5, 5)`, "4,4: 0 255 0 255|6,4: 0 0 0 0"},
		{"corners of a rectangle", `ctx.roundRect(0, 0, 40, 30, [0, { x: 20, y: 10 }]); ctx.fill()`, "0,0: 0 0 0 255|39,0: 0 0 0 0|24,1: 0 0 0 255"},
		{"rectangle drawn backwards", `ctx.roundRect(40, 30, -40, -30, [10, 0, 0, 0]); ctx.fill()`, "39,29: 0 0 0 0|0,0: 0 0 0 255"},
		{"picture whose src changes", `const i = document.createElement("img"); ctx.drawImage(i, 0, 0); ctx.fillRect(0, 0, 1, 1)`, "0,0: 0 0 0 255|3,3: 0 0 0 0"},
		{"alpha above 1", `ctx.fillStyle = "rgba(0, 255, 0, 2)"; ctx.fillRect(0, 0, 9, 9)`, "5,5: 0 255 0 255"},
		{"whole circle backwards", `ctx.arc(20, 15, 10, 0, 2 * Math.PI, true); ctx.fill()`, "20,15: 0 0 0 255|20,8: 0 0 0 255"},
		{"points", `ctx.rect(0, 0, 10, 10); const hits = [ctx.isPointInPath(5, 5), ctx.isPointInPath(10, 10), ctx.isPointInPath(11, 5), ctx.isPointInStroke(0.2, 5), ctx.isPointInStroke(5, 5)];
			ctx.fillStyle = hits.join() === "true,true,false,true,false" ? "lime" : "red"; ctx.fillRect(0, 0, 9, 9)`, "5,5: 0 255 0 255"},
		{"text of several letters", `ctx.font = "40px sans-serif"; ctx.fillText("\u2014.", -5, 25)`, "5,10: 0 0 0 255|5,23: 0 0 0 0"},
		{"turned text", `ctx.font = "20px sans-serif"; ctx.translate(20, 0); ctx.rotate(Math.PI / 2); ctx.fillText("\u2014\u2014\u2014", 0, 0);
			let n = 0; const d = ctx.getImageData(20, 0, 15, 30).data; for (let y = 5; y < 25; y++) { let row = 0; for (let x = 0; x < 15; x++) row += d[(y * 15 + x) * 4 + 3]; if (row > 0) n++; }
			ctx.setTransform(1, 0, 0, 1, 0, 0); ctx.fillStyle = n === 20 ? "lime" : "red"; ctx.fillRect(0, 0, 5, 5)`, "2,2: 0 255 0 255"},
		{"line around text", `ctx.font = "bold 200px sans-serif"; ctx.lineWidth = 4; ctx.strokeText("I", 0, 100);
			const d = ctx.getImageData(0, 12, 40, 1).data, a = []; for (let x = 0; x < 40; x++) a.push(d[x * 4 + 3] > 200 ? 1 : 0);
			ctx.clearRect(0, 0, 40, 30); ctx.fillStyle = /^0+1111?0+$/.test(a.join("")) ? "lime" : "red"; ctx.fillRect(0, 0, 3, 3)`, "1,1: 0 255 0 255"},
	} {
		var got string
		points := ""
		var x, y int
		for i, one := range strings.Split(c.want, "|") {
			_, _ = fmt.Sscanf(one, "%d,%d:", &x, &y)
			if i > 0 {
				points += ","
			}
			points += fmt.Sprintf("[%d,%d]", x, y)
		}
		evalTo(t, p, `const c = document.createElement("canvas"); c.width = 40; c.height = 30; const ctx = c.getContext("2d");
			`+c.code+`;
			ctx.setTransform(1, 0, 0, 1, 0, 0);
			return [`+points+`].map(([x, y]) => x + "," + y + ": " + [...ctx.getImageData(x, y, 1, 1).data].join(" ")).join("|")`, &got)
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	var got string
	evalTo(t, p, `const c = document.createElement("canvas"); c.width = c.height = 4; const ctx = c.getContext("2d", { alpha: false });
		const a = [...ctx.getImageData(0, 0, 1, 1).data]; ctx.fillRect(0, 0, 4, 4); ctx.clearRect(0, 0, 4, 4); return a.concat([...ctx.getImageData(0, 0, 1, 1).data], ctx.getContextAttributes().alpha).join()`, &got)
	if got != "0,0,0,255,0,0,0,255,false" {
		t.Errorf("without alpha: %s", got)
	}
}
