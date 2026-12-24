package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

const authInputPage = `<!doctype html><html><head><style>body{margin:0;font-family:sans-serif}
	input{display:block;width:300px;height:30px}</style></head><body>
	<input id="email" type="email">
	<div id="next" style="display:inline-block"><button id="btn" style="display:inline-block;width:80px;height:40px">
		<div class="ripple"></div><span>Next</span></button></div>
	<input id="guarded" type="text" style="margin-top:20px">
	<script>
		window.log = [];
		const email = document.getElementById("email");
		["keydown","keypress","beforeinput","input","keyup"].forEach((t) => email.addEventListener(t, (e) =>
			log.push(t + ":" + e.isTrusted + ":" + (e.inputType || e.key || ""))));
		const btn = document.getElementById("btn");
		["pointerdown","mousedown","pointerup","mouseup","click"].forEach((t) => btn.addEventListener(t, (e) =>
			log.push(t + ":" + e.isTrusted + ":" + (e.clientX > 0) + ":" + e.constructor.name)));
		document.getElementById("guarded").addEventListener("mousedown", (e) => e.preventDefault());
	</script></body></html>`

func loadAuthInputPage(t *testing.T) *Page {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, authInputPage)
	}))
	t.Cleanup(srv.Close)
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.LayoutBox(800, nil)
	return p
}

func pageLog(t *testing.T, p *Page) []string {
	t.Helper()
	s, err := p.EvalConsole(`log.join("|")`)
	if err != nil {
		t.Fatal(err)
	}
	s = strings.Trim(s, `"`)
	_, _ = p.EvalConsole(`log.length = 0`)
	if s == "" {
		return nil
	}
	return strings.Split(s, "|")
}

func TestKeyInputEventOrder(t *testing.T) {
	p := loadAuthInputPage(t)
	email := p.Doc.ByID("email")
	x, y, w, h, ok := p.Rect(email)
	if !ok {
		t.Fatal("no rect for input")
	}
	if res := p.Click(x+w/2, y+h/2, nil); res.Focus != email {
		t.Fatalf("click did not focus input: %+v", res)
	}
	_ = pageLog(t, p)
	p.KeyInput(email, KeyInputEvent{Text: "a"})
	got := strings.Join(pageLog(t, p), " ")
	want := "keydown:true:a keypress:true:a beforeinput:true:insertText input:true:insertText keyup:true:a"
	if got != want {
		t.Errorf("typing order:\n got %s\nwant %s", got, want)
	}
	p.KeyInput(email, KeyInputEvent{Key: "Backspace"})
	got = strings.Join(pageLog(t, p), " ")
	want = "keydown:true:Backspace beforeinput:true:deleteContentBackward input:true:deleteContentBackward keyup:true:Backspace"
	if got != want {
		t.Errorf("backspace order:\n got %s\nwant %s", got, want)
	}
	if v := email.Get("value"); v != "" {
		t.Errorf("value after a + backspace = %q", v)
	}
}

func TestClickPointerSequenceOnInlineBlockButton(t *testing.T) {
	p := loadAuthInputPage(t)
	btn := p.Doc.ByID("btn")
	x, y, w, h, ok := p.Rect(btn)
	if !ok || w < 79 || h < 39 {
		t.Fatalf("button rect %v %v %v %v %v, want 80x40", x, y, w, h, ok)
	}
	_ = pageLog(t, p)
	p.Click(x+w/2, y+h/2, nil)
	got := strings.Join(pageLog(t, p), " ")
	want := "pointerdown:true:true:PointerEvent mousedown:true:true:MouseEvent pointerup:true:true:PointerEvent " +
		"mouseup:true:true:MouseEvent click:true:true:PointerEvent"
	if got != want {
		t.Errorf("click sequence:\n got %s\nwant %s", got, want)
	}
}

func TestCanceledMousedownDoesNotFocus(t *testing.T) {
	p := loadAuthInputPage(t)
	g := p.Doc.ByID("guarded")
	x, y, w, h, ok := p.Rect(g)
	if !ok {
		t.Fatal("no rect")
	}
	if res := p.Click(x+w/2, y+h/2, nil); res.Focus == g {
		t.Errorf("mousedown.preventDefault() still focused the input")
	}
}

// The keys that a person presses have the old fields too, which pages such as
// accounts.google.com go by.
func TestKeyFields(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", `<!doctype html><input id=in><script>var seen = [];
		for (const k of ["keydown", "keypress", "keyup"]) document.body.addEventListener(k, (e) => seen.push([k, e.charCode, e.keyCode, e.which, e.code].join(" ")));</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct {
		ev   KeyInputEvent
		want string
	}{
		{KeyInputEvent{Key: "Enter"}, "keydown 0 13 13 Enter,keypress 13 13 13 Enter,keyup 0 13 13 Enter"},
		{KeyInputEvent{Key: "Backspace"}, "keydown 0 8 8 Backspace,keyup 0 8 8 Backspace"},
		{KeyInputEvent{Key: "ArrowDown"}, "keydown 0 40 40 ArrowDown,keyup 0 40 40 ArrowDown"},
		{KeyInputEvent{Text: "a"}, "keydown 0 65 65 KeyA,keypress 97 97 97 KeyA,keyup 0 65 65 KeyA"},
		{KeyInputEvent{Text: "."}, "keydown 0 190 190 Period,keypress 46 46 46 Period,keyup 0 190 190 Period"},
	} {
		p.KeyInput(p.Doc.ByID("in"), c.ev)
		if got, _ := p.EvalConsole(`seen.splice(0).join()`); strings.Trim(got, `"'`) != c.want {
			t.Errorf("%+v:\n got %s\nwant %s", c.ev, got, c.want)
		}
	}
}
