package content

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"godeep/pkg/web/layout"
)

func TestSelectMenu(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><body style="margin:0"><select id=s style="display:block">
<option value=1>One<option value=2 disabled>Two<option value=3 id=o3>Three<option value=4>Four</select><p id=log></p>
<script>const s=document.getElementById("s"),l=document.getElementById("log");for(const e of["input","change","click"])s.addEventListener(e,()=>{l.textContent+=e+s.value+" "})</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.SetViewport(400, 300)
	sel := p.Doc.ByID("s")
	log := func(want string) {
		t.Helper()
		if got := p.Doc.ByID("log").TextContent(); got != want {
			t.Errorf("the page saw %q, want %q", got, want)
		}
	}
	shown := func(want string) {
		t.Helper()
		b := layout.FindBox(p.LayoutBox(400, sel), sel)
		if got := b.Lines[0].Runs[0].Text; got != want {
			t.Errorf("it shows %q, want %q", got, want)
		}
	}
	shown("One")
	if res := p.Click(5, 5, nil); res.Focus != sel || !p.MenuOpen() {
		t.Fatalf("a click: %+v, open %v", res, p.MenuOpen())
	}
	p.LayoutBox(400, sel)
	rows := p.menu.Rows
	if f := os.Getenv("GOMIUM_SHOTS"); f != "" {
		img := image.NewNRGBA(image.Rect(0, 0, 800, 300))
		p.RenderViewport(img, 2, sel)
		w, _ := os.Create(filepath.Join(f, "selectmenu.png"))
		_ = png.Encode(w, img)
		w.Close()
		rows = p.menu.Rows
	}
	if len(rows) != 4 {
		t.Fatalf("%d rows", len(rows))
	}
	p.Click(5, rows[1].Y+3, sel) // disabled
	if !p.MenuOpen() {
		t.Error("a disabled option closed the list")
	}
	if !p.MouseMove(5, rows[2].Y+3) || p.menu.hot != p.Doc.ByID("o3") {
		t.Error("the option under the mouse isn't marked")
	}
	p.Click(5, rows[2].Y+3, sel)
	shown("Three")
	log("click1 input3 change3 ")
	if p.MenuOpen() {
		t.Error("the list is still open")
	}

	p.Click(5, 5, sel)
	p.LayoutBox(400, sel)
	p.Click(390, 290, sel) // elsewhere
	if p.MenuOpen() {
		t.Error("a click elsewhere left the list open")
	}
	log("click1 input3 change3 click3 ")

	p.KeyInput(sel, KeyInputEvent{Key: "ArrowUp"}) // over the disabled one
	shown("One")
	p.KeyInput(sel, KeyInputEvent{Text: "f"})
	shown("Four")
	p.KeyInput(sel, KeyInputEvent{Key: "Enter"})
	p.LayoutBox(400, sel)
	p.KeyInput(sel, KeyInputEvent{Key: "Home"})
	shown("Four")
	if res := p.KeyInput(sel, KeyInputEvent{Key: "Escape"}); p.MenuOpen() || res.Blur {
		t.Error("Escape closes the list and nothing else")
	}
	shown("Four")
}
