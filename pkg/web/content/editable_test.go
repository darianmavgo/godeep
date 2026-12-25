package content

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed testdata/editcases.js
var editScript string

// What Chromium 143 made of the same commands: a case, then its outcome.
//
//go:embed testdata/editcases.txt
var editCases string

func TestExecCommand(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	if _, err := p.EvalV8(t.Context(), editScript); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(editCases, "\r", "")), "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		got, err := p.EvalV8(t.Context(), "editCases(["+lines[i]+"])[0]")
		if want := strings.TrimSpace(lines[i+1]); err != nil || strings.TrimSpace(got) != want {
			t.Errorf("%s: %v\n got %s\nwant %s", lines[i], err, got, want)
		}
	}
}

const editPage = `<!doctype html><style>body{margin:10px;font:16px Arial}#h{width:300px;padding:5px}</style>
<div id=h contenteditable>one two</div><div id=e contenteditable></div><p id=p>rest <a id=a href=/x>link</a></p>
<script>window.log = []; for (const k of ["beforeinput", "input", "keydown", "focus", "blur"]) h.addEventListener(k, (e) => log.push(k + ":" + (e.inputType || e.key || "") + ":" + (e.data ?? "") + (e.getTargetRanges ? e.getTargetRanges().length : "")))</script>`

func TestEditWithKeys(t *testing.T) {
	p := loadHTML(t, editPage)
	h := p.Doc.ByID("h")
	b := layoutBoxOf(t, p, "h")
	res := p.Click(b[0]+b[2]-10, b[1]+b[3]/2, nil)
	if res.Focus != h {
		t.Fatalf("a click gives the focus to %v", res.Focus)
	}
	key := func(evs ...KeyInputEvent) {
		for _, ev := range evs {
			p.KeyInput(h, ev)
		}
	}
	key(KeyInputEvent{Text: "!"})
	evals(t, p, [][2]string{
		{`h.innerHTML + getSelection().focusOffset`, "one two!8"},
		{`log.join()`, "focus::,keydown:!:,beforeinput:insertText:!1,input:insertText:!0"},
		{`document.activeElement.id + h.isContentEditable + p.isContentEditable + h.matches(":read-write") + h.matches(":focus-visible")`, "htruefalsetruetrue"},
	})
	x, y, height, ok := p.caretNow()
	if !ok || height < 14 || x < b[0]+60 || y < b[1] {
		t.Errorf("caret at %v, %v, %v high, %v", x, y, height, ok)
	}
	key(KeyInputEvent{Key: "ArrowLeft", Word: true}, KeyInputEvent{Key: "ArrowLeft", Word: true, Shift: true}, KeyInputEvent{Text: "2"})
	evals(t, p, [][2]string{{`h.innerHTML`, "one 2!"}}) // the word before the sign is "two"
	key(KeyInputEvent{Key: "Undo"}, KeyInputEvent{Key: "Undo"}, KeyInputEvent{Key: "Redo"})
	key(KeyInputEvent{Key: "End"}, KeyInputEvent{Key: "Enter"}, KeyInputEvent{Text: "x"}, KeyInputEvent{Key: "ArrowUp"}, KeyInputEvent{Key: "Home"}, KeyInputEvent{Key: "Bold"}, KeyInputEvent{Text: "B"})
	key(KeyInputEvent{Key: "ArrowDown"}, KeyInputEvent{Key: "End"}, KeyInputEvent{Text: "a\nb", Paste: true}, KeyInputEvent{Key: "Backspace"})
	evals(t, p, [][2]string{{`h.innerHTML`, "<b>B</b>one two!<div>xa</div><div><br></div>"}})
	evals(t, p, [][2]string{{`h.addEventListener("beforeinput", (e) => e.preventDefault()); 1`, "1"}})
	key(KeyInputEvent{Text: "no"}, KeyInputEvent{Key: "Backspace"}, KeyInputEvent{Key: "SelectAll"}, KeyInputEvent{Key: "Cut"})
	evals(t, p, [][2]string{{`h.innerHTML + String(getSelection()).trim()`, "<b>B</b>one two!<div>xa</div><div><br></div>Bone two!\nxa"}})
}

func (p *Page) caretNow() (x, y, h float64, ok bool) {
	p.LayoutBox(800, p.FocusedByScript())
	p.markSelected()
	return p.AreaCaret()
}

// An empty part has the height of a line, and gets the caret from a click.
func TestEditEmpty(t *testing.T) {
	p := loadHTML(t, editPage)
	e := p.Doc.ByID("e")
	b := layoutBoxOf(t, p, "e")
	if b[3] < 17 {
		t.Fatalf("%v high", b[3])
	}
	if res := p.Click(b[0]+100, b[1]+5, nil); res.Focus != e {
		t.Fatal("no focus")
	}
	if x, y, h, ok := p.caretNow(); !ok || x != b[0] || y < b[1] || h < 14 {
		t.Errorf("caret at %v, %v, %v high, %v", x, y, h, ok)
	}
	for _, ev := range []KeyInputEvent{{Text: "a"}, {Key: "Enter"}, {Key: "Enter"}, {Text: "b"}, {Key: "ArrowUp"}} {
		p.KeyInput(e, ev)
	}
	_, y1, _, _ := p.caretNow()
	if y1 < b[1]+15 || y1 > b[1]+25 {
		t.Errorf("the caret is at %v, not on the second line of %v", y1, b)
	}
	p.KeyInput(e, KeyInputEvent{Text: "m"})
	evals(t, p, [][2]string{{`e.innerHTML`, "a<div>m</div><div>b</div>"}})
}

// Scripts focus what is edited, and commands work in fields too.
func TestEditByScript(t *testing.T) {
	p := loadHTML(t, editPage+`<input id=i value=abc><div id=n contenteditable>a<span contenteditable=false>no</span>b</div>`)
	evals(t, p, [][2]string{
		{`h.focus(); getSelection().anchorNode === h.firstChild && getSelection().anchorOffset`, "0"},
		{`document.execCommand("insertText", false, "x"); h.innerHTML`, "xone two"},
		{`i.focus(); i.select(); document.execCommand("insertText", false, "new") + i.value`, "truenew"},
		{`i.setSelectionRange(1, 2); document.execCommand("delete"); i.value`, "nw"},
		{`getSelection().collapse(p.firstChild, 1); document.execCommand("insertText", false, "x")`, "false"},
		{`getSelection().collapse(n.firstChild, 1); getSelection().modify("move", "forward", "character"); document.execCommand("insertText", false, "x"); n.innerHTML`, `a<span contenteditable="false">no</span>xb`},
		{`document.designMode = "on"; "" + p.isContentEditable + document.execCommand("selectAll") + document.designMode`, "truetrueon"},
		{`document.designMode = "off"; p.isContentEditable + ""`, "false"},
		{`try { p.contentEditable = "what" } catch (e) { e.name + p.contentEditable }`, "SyntaxErrorinherit"},
	})
}

// Lists, indenting and alignment change what is selected and no more. The
// results are Chromium 162's.
func TestEditLists(t *testing.T) {
	p := loadHTML(t, `<!doctype html><div id=e contenteditable></div><script>
const run = (html, from, to, command) => {
	e.innerHTML = html;
	getSelection().setBaseAndExtent(document.getElementById(from), 0, document.getElementById(to), 1);
	const ok = document.execCommand(command);
	return ok + e.innerHTML.replace(/ (id|style|class)="[^"]*"/g, "");
};</script>`)
	evalAll(t, p, [][2]string{
		{`run("<ul><li>a</li><li id=b>b</li><li>c</li></ul>", "b", "b", "insertorderedlist")`, "true<ul><li>a</li></ul><ol><li>b</li></ol><ul><li>c</li></ul>"},
		{`run("<ol><li>a</li></ol><p id=b>b</p><ol><li>c</li></ol>", "b", "b", "insertorderedlist")`, "true<ol><li>a</li><li>b</li><li>c</li></ol>"},
		{`run("<ol><li id=a>a</li><ol><li>b</li></ol></ol>", "a", "a", "indent")`, "true<ol><ol><li>a</li><li>b</li></ol></ol>"},
		{`run("<table><tbody><tr><td id=a>a</td><td id=b>b</td></tr></tbody></table>", "a", "b", "insertunorderedlist")`, "true<table><tbody><tr><td><ul><li>a</li></ul></td><td><ul><li>b</li></ul></td></tr></tbody></table>"},
		{`run("<p id=a>a</p>", "a", "a", "outdent")`, "true<p>a</p>"},
		{`run("<p id=a>a</p>", "a", "a", "justifyleft") + a.hasAttribute("style")`, "true<p>a</p>false"},
		{`run("<p id=a>a</p>", "a", "a", "justifyright") + a.style.textAlign`, "true<p>a</p>right"},
	})
}

// Deleting, typing and new paragraphs next to spaces, in boxes and in lists.
// The results are Chromium 162's.
func TestEditSpaces(t *testing.T) {
	p := loadHTML(t, `<!doctype html><div id=e contenteditable></div><div id=plain contenteditable=plaintext-only>text</div><script>
const run = (html, id, at, command, value) => {
	e.innerHTML = html;
	const n = document.getElementById(id).firstChild;
	getSelection().collapse(n, at < 0 ? n.data.length : at);
	document.execCommand(command, false, value);
	return e.innerHTML.replace(/ (id|style)="[^"]*"/g, "");
};</script>`)
	evalAll(t, p, [][2]string{
		{`run("<p id=a>a&nbsp; &nbsp;b</p>", "a", 2, "delete")`, "<p>a&nbsp; b</p>"},
		{`run("<p id=a>foo  bar</p>", "a", 3, "forwarddelete")`, "<p>foobar</p>"},
		{`run("<p id=a>  abc</p>", "a", 3, "delete")`, "<p>bc</p>"},
		{`run("<pre id=a>foo\n\nbar</pre>", "a", 3, "forwarddelete")`, "<pre>foo\nbar</pre>"},
		{`run("<div style='display:flex'><span>abc</span><span id=a>def</span></div>", "a", 0, "delete")`, "<div><span>abcdef</span></div>"},
		{`run("<p id=a>abc</p>", "a", -1, "inserttext", " ")`, "<p>abc&nbsp;</p>"},
		{`run("<ol><li><div id=a>foobar</div></li></ol>", "a", 3, "insertparagraph")`, "<ol><li><div>foo</div></li><li><div>bar</div></li></ol>"},
		{`getSelection().selectAllChildren(plain); document.execCommand("bold") + plain.innerHTML + document.queryCommandEnabled("bold")`, "falsetextfalse"},
	})
}
