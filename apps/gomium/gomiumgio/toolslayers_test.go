package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// TestToolsLayers has the Layers panel of the developer tools show the layers of a page, their
// details and how one is painted.
func TestToolsLayers(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "pkg", "web", "devtools", "testdata", "layers", "sticky.html"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(page)
	}))
	defer srv.Close()
	r := &recorderRig{settingsRig: openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")}
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.tab = r.win.tab()
	r.tools = r.tab.tools
	r.tools.front.Show("layers")
	r.toolsSay("#document", "Details")
	key1 := func(name string) { // for the list of layers
		r.t.Helper()
		if r.run1(`(() => { let n = document.activeElement; while (n?.shadowRoot?.activeElement) n = n.shadowRoot.activeElement;
			n.dispatchEvent(new KeyboardEvent("keydown", { key: `+strconv.Quote(name)+`, bubbles: true, cancelable: true, composed: true })); return n.tagName; })()`) == "BODY" {
			t.Error("nothing in the tools has the focus")
		}
		r.pause(4)
	}
	const row = `const row = (what) => { const find = (n) => { if (n.nodeType === 1 && /^(TR|LI)$/.test(n.tagName) && n.textContent.trim().startsWith(what)) { const b = n.getBoundingClientRect(); if (b.height && b.height < 40) return n; }
		for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } }; return find(document.body); };`
	place := func(what string) (x, y float32) {
		r.t.Helper()
		got := ""
		r.wait(what, func() bool {
			got = r.run1(`(() => { ` + row + ` const b = row(` + strconv.Quote(what) + `)?.getBoundingClientRect(); return b ? (b.x + 40) + " " + (b.y + b.height / 2) : ""; })()`)
			return got != ""
		})
		if _, err := fmt.Sscan(got, &x, &y); err != nil {
			t.Fatal(got, err)
		}
		return x, y + float32(r.tools.tab.viewY)
	}
	x, y := place("#1")
	r.mouse(x, y, pointer.ButtonPrimary)
	key1("ArrowRight")
	r.toolsSay("div#will")
	x, y = place("div#will")
	r.mouse(x, y, pointer.ButtonPrimary)
	r.toolsSay("200 × 60")
	shot(t, r.win, "tools-layers", image.Pt(1264, 892))
	if r.run1(`(() => { const find = (n) => { if (n.nodeType === 3 && n.data.trim() === "Paints") return n.parentElement || n.parentNode.host;
		for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } }; const n = find(document.body); n?.click(); return String(!!n); })()`) != "true" {
		t.Fatal("no box for the paints")
	}
	r.pause(90)
	r.pointer(pointer.Press, x, y, pointer.ButtonSecondary)
	r.pointer(pointer.Release, x, y, 0)
	r.pause(30)
	it := slices.IndexFunc(r.win.menu.items, func(it menuItem) bool { return it.label == "Show paint profiler" })
	if it < 0 {
		t.Fatalf("no paint profiler in the menu: %v", r.win.menu.items)
	}
	m := r.win.menu.rows[it]
	r.click(float32(m.Min.X+20), float32(m.Min.Y+m.Dy()/2))
	r.toolsSay("Profiler", "drawTextBlob")
	r.pause(60)
	shot(t, r.win, "tools-layers-profiler", image.Pt(1264, 892))
}
