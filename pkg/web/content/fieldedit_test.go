package content

import (
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

const fieldPage = `<!doctype html><body style="margin:8px"><style>input,textarea{font:16px/20px Arial;margin:0;padding:2px;border:1px solid}</style>
<input id=a value="one two, three" style="width:200px;display:block"><textarea id=t style="width:200px;height:64px;display:block">first line
second
a third line that is too long for one line of it</textarea>
<input id=long style="width:80px;display:block" value="much longer than the field is"><input id=pw type=password value="secret word" style="display:block"><input id=max maxlength=5 value=abc style="display:block"><input id=ro readonly value=fixed style="display:block">
<script>globalThis.log = []; for (const k of ["beforeinput", "input", "select"]) document.addEventListener(k, (e) => log.push(k + ":" + (e.inputType || e.target.id)));
const $ = (id) => document.getElementById(id), at = (id) => [$(id).selectionStart, $(id).selectionEnd, $(id).selectionDirection].join();</script>`

// fieldKeys types: a word in {} is a key, with S- for Shift and W- for Ctrl.
func fieldKeys(p *Page, n *dom.Node, keys string) {
	for keys != "" {
		end := strings.IndexByte(keys, '}')
		if keys[0] != '{' {
			p.KeyInput(n, KeyInputEvent{Text: keys[:1]})
			keys = keys[1:]
			continue
		}
		var ev KeyInputEvent
		k := keys[1:end]
		k, ev.Shift = strings.CutPrefix(k, "S-")
		k, ev.Word = strings.CutPrefix(k, "W-")
		ev.Key = k
		p.KeyInput(n, ev)
		keys = keys[end+1:]
	}
}

func TestFieldKeys(t *testing.T) {
	for _, c := range []struct{ id, keys, value, at string }{
		{"a", "{End}x", "one two, threex", "15,15,forward"},
		{"a", "{ArrowRight}{ArrowRight}X", "onXe two, three", "3,3,forward"},
		{"a", "{W-ArrowRight}X", "one Xtwo, three", "5,5,forward"},
		{"a", "{End}{W-Backspace}", "one two, ", "9,9,forward"},
		{"a", "{W-Delete}", "two, three", "0,0,forward"},
		{"a", "{End}{S-ArrowLeft}{S-ArrowLeft}", "one two, three", "12,14,backward"},
		{"a", "{End}{S-ArrowLeft}{S-ArrowLeft}{ArrowLeft}", "one two, three", "12,12,forward"},
		{"a", "{SelectAll}z", "z", "1,1,forward"},
		{"a", "{SelectAll}{Cut}", "", "0,0,forward"},
		{"a", "{End}xyz{Undo}", "one two, three", "14,14,forward"},
		{"a", "{End}xyz{Undo}{Redo}", "one two, threexyz", "17,17,forward"},
		{"a", "{S-End}{Backspace}{Undo}", "one two, three", "0,14,forward"},
		{"a", "{ArrowDown}", "one two, three", "14,14,forward"},
		{"t", "{ArrowDown}{End}!", "first line\nsecond!\na third line that is too long for one line of it", "18,18,forward"},
		{"t", "{End}{ArrowDown}{ArrowUp}!", "first line!\nsecond\na third line that is too long for one line of it", "11,11,forward"},
		{"t", "{ArrowRight}{Enter}", "f\nirst line\nsecond\na third line that is too long for one line of it", "2,2,forward"},
		{"t", "{W-End}{Enter}", "first line\nsecond\na third line that is too long for one line of it\n", "67,67,forward"},
		{"max", "{End}defg", "abcde", "5,5,forward"},
		{"ro", "{End}x{Backspace}", "fixed", "5,5,forward"},
	} {
		p := loadHTML(t, fieldPage)
		n := p.Doc.ByID(c.id)
		p.LayoutBox(800, n)
		fieldKeys(p, n, c.keys)
		if got := nodeValue(n); got != c.value {
			t.Errorf("%s %s: %q, want %q", c.id, c.keys, got, c.value)
		}
		if got, err := p.EvalV8(t.Context(), `at("`+c.id+`")`); err != nil || got != c.at {
			t.Errorf("%s %s: at %q (%v), want %q", c.id, c.keys, got, err, c.at)
		}
	}
}

// The caret goes to where the mouse is, and is always in the field.
func TestFieldMouse(t *testing.T) {
	p := loadHTML(t, fieldPage)
	a := p.Doc.ByID("a")
	point := func(n *dom.Node, i int) (x, y float64) {
		p.LayoutBox(800, n)
		x, y, h := p.linesOf(n).Caret(i)
		return x + 1, y + h/2
	}
	click := func(n *dom.Node, i int) {
		x, y := point(n, i)
		p.Press(x, y, p.lastFocused)
		p.Release(x, y, n)
	}
	x0, y0 := point(a, 1)
	p.Press(x0, y0, nil)
	x1, _ := point(a, 6)
	p.MouseMove(x1, y0)
	p.Release(x1, y0, a)
	if got := p.SelectedText(); got != "ne tw" {
		t.Errorf("dragged over %q", got)
	}
	p.sel.x = -100
	click(a, 5)
	click(a, 5)
	if got := p.SelectedText(); got != "two" {
		t.Errorf("a double click selects %q", got)
	}
	click(a, 5)
	if got := p.SelectedText(); got != "one two, three" {
		t.Errorf("a triple click selects %q", got)
	}
	area := p.Doc.ByID("t")
	p.sel.x = -100
	click(area, 13)
	click(area, 13)
	click(area, 13)
	if got := p.SelectedText(); got != "second" {
		t.Errorf("a triple click in the second line selects %q", got)
	}
	pw := p.Doc.ByID("pw")
	p.sel.x = -100
	click(pw, 3)
	click(pw, 3)
	if e := p.editing(pw); e.from != 0 || e.to != 11 || p.SelectedText() != "" {
		t.Errorf("a double click in a password selects %d to %d, %q", e.from, e.to, p.SelectedText())
	}

	long := p.Doc.ByID("long")
	p.LayoutBox(800, long)
	for _, k := range []string{"{End}", "{Home}", "{W-ArrowRight}{W-ArrowRight}{W-ArrowRight}", "{End}{Backspace}", "{End}{ArrowLeft}{ArrowLeft}"} {
		fieldKeys(p, long, k)
		p.LayoutBox(800, long)
		b := p.boxIndex().Box(long)
		if b.CaretX < b.X+2 || b.CaretX > b.X+b.W-2 {
			t.Errorf("after %s the caret is at %v, the field from %v to %v", k, b.CaretX, b.X, b.X+b.W)
		}
	}
	fieldKeys(p, area, "{W-End}")
	p.LayoutBox(800, area)
	b := p.boxIndex().Box(area)
	if b.CaretY < b.Y || b.CaretY+b.CaretH > b.Y+b.H {
		t.Errorf("at the end the caret is at %v, the field from %v to %v", b.CaretY, b.Y, b.Y+b.H)
	}
}

// A line break that is selected shows, also on an empty line.
func TestFieldMarks(t *testing.T) {
	p := loadHTML(t, "<!doctype html><textarea id=t>a\n\nb</textarea>")
	n := p.Doc.ByID("t")
	p.LayoutBox(800, n)
	p.SetFieldSelection(n, 1, 4, false)
	p.LayoutBox(800, n)
	b := p.boxIndex().Box(n)
	if len(b.Lines) != 3 {
		t.Fatalf("%d lines", len(b.Lines))
	}
	if m := b.Lines[1].Runs[0].Marked; m == nil || !m.Tail {
		t.Errorf("the empty line has %+v", m)
	}
	if m := b.Lines[2].Runs[0].Marked; m == nil || m.To != 1 || m.Tail {
		t.Errorf("the last line has %+v", m)
	}
	p.SetFieldSelection(n, 0, 0, false)
	p.LayoutBox(800, n)
	for i, ln := range b.Lines {
		if ln.Runs[0].Marked != nil {
			t.Errorf("line %d is still marked", i)
		}
	}
}

// What scripts see and do is as in Chromium.
func TestFieldSelectionAPI(t *testing.T) {
	p := loadHTML(t, `<!doctype html><input id=a value=abc><textarea id=t>hello</textarea><input id=n type=number value=5><script>
const a = document.getElementById("a"), t = document.getElementById("t"), n = document.getElementById("n");
const s = (e) => [e.selectionStart, e.selectionEnd, e.selectionDirection].join();
const fails = (f) => { try { f(); return "no" } catch (x) { return x.name } };</script>`)
	for _, c := range [][2]string{
		{`s(a)`, "0,0,forward"}, {`s(t)`, "0,0,forward"}, {`s(n)`, ",,"},
		{`a.value = "abcd"; s(a)`, "4,4,forward"},
		{`t.value = "hello"; s(t)`, "0,0,forward"}, {`t.value = "he"; s(t)`, "2,2,forward"},
		{`a.setSelectionRange(1, 3, "backward"); s(a)`, "1,3,backward"},
		{`a.setSelectionRange(9, 2); s(a)`, "2,2,forward"},
		{`a.selectionStart = 1; s(a)`, "1,2,forward"}, {`a.selectionEnd = 0; s(a)`, "0,0,forward"},
		{`a.select(); s(a)`, "0,4,forward"},
		{`a.setRangeText("ZZ"); a.value + s(a)`, "ZZ0,2,forward"},
		{`a.setRangeText("q", 1, 2, "select"); a.value + s(a)`, "Zq1,2,forward"},
		{`a.setRangeText("w", 0, 1, "end"); a.value + s(a)`, "wq1,1,forward"},
		{`fails(() => n.setSelectionRange(0, 1)) + fails(() => { n.selectionStart = 1 }) + fails(() => a.setRangeText("w", 3, 1))`, "InvalidStateErrorInvalidStateErrorIndexSizeError"},
	} {
		if got, err := p.EvalV8(t.Context(), c[0]); err != nil || got != c[1] {
			t.Errorf("%s: %q (%v), want %q", c[0], got, err, c[1])
		}
	}
}

func loadHTML(t *testing.T, html string) *Page {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), "https://fields.test/", html, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}
