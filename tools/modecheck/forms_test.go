//go:build signin

package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/mode"
	"godeep/tools/wiretap"
)

// Forms filled in with keys and clicks, the same in Chromium 162 and in Gomium
// as chromium162, and what each of them sends (docs/Testing.md, "Forms"):
//
//	go test -tags signin -v -count=1 -run TestFormsHere ./tools/modecheck    a site on this computer
//	go test -tags signin -v -count=1 -run TestFormsLive ./tools/modecheck    two pages made for trying forms, each sent once

var only = flag.String("form", "", "TestFormsHere: the name of the only form to try")

// act is one thing that a person does.
type act struct {
	do   string  // click, ctrl-click, type, key, file
	what string  // a selector, a text, or the name of a key
	at   float64 // click: how far from the left of the element to the right; 0: in the middle
}

func click(selector string) act      { return act{do: "click", what: selector} }
func typed(text string) act          { return act{do: "type", what: text} }
func press(name string) act          { return act{do: "key", what: name} }
func in(selector, text string) []act { return []act{click(selector), typed(text)} }

type formPage struct {
	name, html string
	fill       []act
	send       []act
	none       bool // Chromium sends nothing
}

const everyField = `<input type=hidden name=hidden value="h&amp;=+ %"><input type=hidden name=_charset_>
<p>text <input name=text> edited <input name=edited> at most 5 <input name=most maxlength=5> readonly <input name=readonly value=fixed readonly> off <input name=off value=off disabled>
<p>search <input type=search name=search> tel <input type=tel name=tel> url <input type=url name=url> email <input type=email name=email>
<p>number <input type=number name=number min=0 max=100 step=0.5> stepped <input type=number name=stepped value=5> list <input name=list list=l><datalist id=l><option value=Paris><option value=Rome></datalist>
<p><textarea name=area rows=3></textarea>
<p><label><input type=checkbox name=check value=a>a</label> <label><input type=checkbox name=check value=b checked>b</label> <label><input type=checkbox name=bare>no value</label>
<label><input type=radio name=radio value=1 checked>1</label> <label><input type=radio name=radio value=2>2</label>
<p>select <select name=select><option value=1>One<option value=2>Two<option>  Three   words </select>
several <select name=several multiple size=4><option>red<option>green<option>blue<option>grey</select>
<p>date <input type=date name=date> time <input type=time name=time> both <input type=datetime-local name=both> month <input type=month name=month> week <input type=week name=week>
<p>range <input type=range name=range min=0 max=10> color <input type=color name=color value="#563d7c"> file <input type=file name=file>
<p><button name=go value=save>Save</button> <button id=send name=go value=send>Send</button> <input type=submit name=other value=Other>`

const outside = `<p>outside <input name=outside form=f>`

func everyPage(name, attrs string) formPage {
	return formPage{name: name, html: "<form id=f method=post action=/send " + attrs + ">" + everyField + "</form>" + outside,
		fill: slices.Concat(
			in("[name=text]", "Zoë Müller & 50% + \"ß\" 😀"),
			in("[name=edited]", "abcd"), []act{press("Backspace"), press("ArrowLeft"), typed("X"), press("Home"), typed("Y"), press("Delete")},
			in("[name=most]", "12345678"), in("[name=search]", "a  b"), in("[name=tel]", "+49 30 1234"), in("[name=url]", "https://example.org/ä"), in("[name=email]", "someone@example.org"),
			in("[name=number]", "12.5"), []act{click("[name=stepped]"), press("ArrowUp"), press("ArrowUp")},
			in("[name=list]", "Rome"),
			in("[name=area]", "one"), []act{press("Enter"), typed("two")},
			[]act{click("[name=check]"), click("[name=bare]"), click("[name=radio][value='2']")},
			[]act{press("Tab"), typed("Tw")}, // on to the select
			[]act{click("[name=several] option:nth-child(2)"), {do: "ctrl-click", what: "[name=several] option:nth-child(4)"}},
			[]act{{do: "click", what: "[name=date]", at: 0.1}, typed("2026"), press("ArrowRight"), typed("1224")}, // the order that this computer has dates in
			[]act{{do: "click", what: "[name=time]", at: 0.1}, typed("0230PM")},
			[]act{{do: "click", what: "[name=both]", at: 0.05}, typed("2026"), press("ArrowRight"), typed("12240230PM")},
			[]act{{do: "click", what: "[name=month]", at: 0.1}, typed("December"), press("ArrowRight"), typed("2026")},
			[]act{{do: "click", what: "[name=week]", at: 0.3}, typed("52"), press("ArrowRight"), typed("2026")},
			[]act{{do: "click", what: "[name=range]", at: 0.8}, press("ArrowLeft")},
			[]act{{do: "file", what: "[name=file]"}},
			in("[name=outside]", "out")),
		send: []act{click("#send")}}
}

var formPages = []formPage{
	everyPage("multipart", "enctype=multipart/form-data"),
	everyPage("urlencoded", ""),
	everyPage("text-plain", "enctype=text/plain"),
	{name: "untouched", html: `<form method=post action=/send enctype=multipart/form-data>` + everyField + `</form>`, send: []act{click("#send")}},
	{name: "wrong-values", html: `<form method=post action=/send><input type=color name=color><input type=range name=range><input type=number name=number value=abc><input type=date name=date value=2026-02-31><input type=email name=email value=" a@b.c "><input name=way dirname=dir><button>Go</button></form>`, send: []act{click("button")}},
	{name: "get-enter", html: `<form action="/send?old=1#x"><input name=q><input name=empty><input type=submit value=Go name=b></form>`,
		fill: in("[name=q]", "grün + 1&2 😀"), send: []act{press("Enter")}},
	{name: "accept-charset", html: `<form method=post action=/send accept-charset=ISO-8859-1><input name=q><input type=hidden name=_charset_><button>Go</button></form>`,
		fill: in("[name=q]", "Müller € 😀"), send: []act{click("button")}},
	{name: "required-empty", html: `<form method=post action=/send><input name=a required><button>Go</button></form>`, send: []act{click("button")}, none: true},
	{name: "required-group", html: `<form method=post action=/send><input type=radio name=r value=1 required><input type=checkbox name=c required><button>Go</button></form>`,
		fill: []act{click("[name=c]")}, send: []act{click("button")}, none: true},
	{name: "pattern-wrong", html: `<form method=post action=/send><input name=a pattern="[a-z]{3}"><button>Go</button></form>`, fill: in("[name=a]", "abcd"), send: []act{click("button")}, none: true},
	{name: "pattern-right", html: `<form method=post action=/send><input name=a pattern="[a-z]{3}"><button>Go</button></form>`, fill: in("[name=a]", "abc"), send: []act{click("button")}},
	{name: "email-wrong", html: `<form method=post action=/send><input name=a type=email><button>Go</button></form>`, fill: in("[name=a]", "nobody"), send: []act{click("button")}, none: true},
	{name: "number-too-high", html: `<form method=post action=/send><input name=a type=number max=10><button>Go</button></form>`, fill: in("[name=a]", "11"), send: []act{click("button")}, none: true},
	{name: "number-letters", html: `<form method=post action=/send><input name=a type=number><button>Go</button></form>`, fill: in("[name=a]", "1x2"), send: []act{click("button")}},
	{name: "number-dot", html: `<form method=post action=/send><input name=a type=number step=any><button>Go</button></form>`, fill: in("[name=a]", "5."), send: []act{click("button")}},
	{name: "date-half", html: `<form method=post action=/send><input name=a type=date><button>Go</button></form>`, fill: []act{{do: "click", what: "[name=a]", at: 0.1}, typed("2026")}, send: []act{click("button")}, none: true},
	{name: "date-keys", html: `<form method=post action=/send><input name=a type=date value=2026-12-31><input name=b type=time value=11:59><button>Go</button></form>`,
		fill: []act{{do: "click", what: "[name=a]", at: 0.1}, press("ArrowUp"), press("Tab"), press("ArrowUp"), press("Tab"), typed("5"), {do: "click", what: "[name=b]", at: 0.1}, press("ArrowUp"), press("ArrowRight"), press("ArrowUp"), press("ArrowRight"), press("ArrowUp")}, send: []act{click("button")}},
	{name: "date-letters", html: `<form method=post action=/send><input name=a type=month><input name=b type=time><button>Go</button></form>`,
		fill: []act{{do: "click", what: "[name=a]", at: 0.1}, typed("jj"), press("ArrowRight"), typed("2026"), {do: "click", what: "[name=b]", at: 0.1}, typed("1345")}, send: []act{click("button")}},
	{name: "button-text-plain", html: `<form method=post action=/send><input name=a><button name=b value=2 formenctype=text/plain>Go</button></form>`, fill: in("[name=a]", "1"), send: []act{click("button")}},
	{name: "novalidate", html: `<form method=post action=/send><input name=a required><button formnovalidate>Go</button></form>`, send: []act{click("button")}},
	{name: "reset", html: `<form method=post action=/send><input name=a value=first><textarea name=t>text</textarea><input type=checkbox name=c checked><select name=s><option>1<option selected>2</select><button type=reset>Reset</button><button id=go>Go</button></form>`,
		fill: slices.Concat(in("[name=a]", "more"), in("[name=t]", "more"), []act{click("[name=c]"), press("Tab"), press("ArrowUp"), click("[type=reset]")}), send: []act{click("#go")}},
	{name: "keyboard", html: `<form method=post action=/send><input name=a><input type=checkbox name=c><input type=radio name=r value=1 checked><input type=radio name=r value=2><select name=s><option>1<option>2</select><button name=b value=x>Go</button></form>`,
		fill: []act{click("[name=a]"), typed("k"), press("Tab"), typed(" "), press("Tab"), press("ArrowDown"), press("Tab"), press("ArrowDown"), press("Tab")}, send: []act{typed(" ")}},
	{name: "other-button", html: `<form method=get action=/wrong><input name=a><button>Go</button><button id=o name=b value=2 formaction=/send formmethod=post formenctype=text/plain>Other</button></form>`,
		fill: in("[name=a]", "1"), send: []act{click("#o")}},
	{name: "image-button", html: `<form method=post action=/send><input name=a value=1><input type=image name=i alt=Go style="width:100px;height:40px"></form>`, send: []act{click("[name=i]")}},
	{name: "label", html: `<form method=post action=/send><label id=l>Name <input name=a></label><label for=c id=m>Check</label><input type=checkbox id=c name=c><button>Go</button></form>`,
		fill: []act{{do: "click", what: "#l", at: 0.05}, typed("by label"), click("#m")}, send: []act{click("button")}},
	{name: "formdata-fetch", html: `<form><input name=a><input type=file name=file><input type=checkbox name=c value=1><button name=b value=2>Go</button></form><script>
document.forms[0].onsubmit=e=>{e.preventDefault();const d=new FormData(e.target,e.submitter);d.append('blob',new Blob(['x\ny'],{type:'text/css'}),'ü.css');fetch('/send',{method:'POST',body:d})}</script>`,
		fill: append(in("[name=a]", "ü 😀"), click("[name=c]")), send: []act{click("button")}},
	{name: "params-fetch", html: `<form><input name=a><textarea name=t></textarea><button name=b value=2>Go</button></form><script>
document.forms[0].onsubmit=e=>{e.preventDefault();fetch('/send',{method:'POST',body:new URLSearchParams([...new FormData(e.target)])})}</script>`,
		fill: slices.Concat(in("[name=a]", "ü ~*'()"), in("[name=t]", "1"), []act{press("Enter"), typed("2")}), send: []act{click("button")}},
	{name: "events-kinds", html: `<form novalidate method=post action=/send><input type=date name=d><input type=number name=n><input type=radio name=r value=1 checked><input type=radio name=r value=2><select name=s multiple><option>1<option>2</select><input type=hidden name=log id=log><button>Go</button></form><script>
const l=[];for(const t of ['beforeinput','input','change'])document.addEventListener(t,e=>{l.push(t+':'+e.target.name+'='+e.target.value+(e.inputType?'/'+e.inputType+'/'+e.data:''));log.value=l.join(' ')},true)</script>`,
		fill: []act{{do: "click", what: "[name=d]", at: 0.1}, typed("2026"), press("ArrowRight"), typed("1224"), press("Backspace"), click("[name=n]"), typed("1x"), press("ArrowUp"), press("Tab"), press("ArrowDown"), click("option"), {do: "ctrl-click", what: "option:nth-child(2)"}}, send: []act{click("button")}},
	{name: "file-events", html: `<form method=post action=/send enctype=multipart/form-data><input type=file name=file multiple accept=".txt"><input type=hidden name=log id=log><button>Go</button></form><script>
const l=[];for(const t of ['input','change','cancel'])document.addEventListener(t,e=>{l.push([e.constructor.name,t,e.isTrusted,e.bubbles,e.cancelable,e.composed,e.target.value,e.target.files.length,e.target.files[0]?.size,e.target.files[0]?.type,e.target.files[0]?.lastModified>1e12].join());log.value=l.join(' ')},true)</script>`,
		fill: []act{{do: "file", what: "[name=file]"}}, send: []act{click("button")}},
	{name: "file-formdata", html: `<form><input type=file name=file><button>Go</button></form><script>
document.forms[0].onsubmit=e=>{e.preventDefault();fetch('/send',{method:'POST',body:new FormData(e.target)})}</script>`,
		fill: []act{{do: "file", what: "[name=file]"}}, send: []act{click("button")}},
	{name: "file-reset", html: `<form method=post action=/send enctype=multipart/form-data><input type=file name=file><button type=reset>Clear</button><button>Go</button></form>`,
		fill: []act{{do: "file", what: "[name=file]"}, click("[type=reset]")}, send: []act{click("button:not([type])")}},
	{name: "events", html: `<form method=post action=/send><input name=a><input type=checkbox name=c><input type=hidden name=log id=log><button>Go</button></form><script>
const l=[];for(const t of ['focus','blur','keydown','keypress','beforeinput','input','keyup','change','click','submit','formdata'])document.addEventListener(t,e=>{l.push(t+':'+(e.target.name||e.target.localName)+(e.key?'='+e.key:'')+(e.data?'='+e.data:''));log.value=l.join(' ')},true)</script>`,
		fill: append(in("[name=a]", "ab"), press("Backspace"), click("[name=c]")), send: []act{click("button")}},
}

func (g inGomium) mouse(ctx context.Context, x, y float64, ctrl bool) error {
	return g.s.ClickAt(ctx, x, y, content.Held{Ctrl: ctrl}) // the test's pages aren't scrolled
}
func (g inGomium) key(ctx context.Context, name, text string) error {
	return g.s.Key(ctx, content.KeyInputEvent{Key: name, Text: text})
}
func (g inGomium) file(ctx context.Context, selector, path string) error {
	if notes, err := perform(ctx, g, []act{{do: "click", what: selector, at: 0.1}}, ""); err != nil || notes != nil {
		return errors.Join(err, errors.New("the file field takes no click"))
	}
	for range 100 { // the file is read beside the page
		select {
		case g.chosen <- path:
			g.wait(200 * time.Millisecond)
			return nil
		default:
			g.wait(20 * time.Millisecond)
		}
	}
	return errors.New("Gomium asked for no file")
}

func (c *inChromium) mouse(ctx context.Context, x, y float64, ctrl bool) error {
	held := 0
	if ctrl {
		held = 2
	}
	for _, what := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		m := map[string]any{"type": what, "x": x, "y": y, "modifiers": held}
		if what != "mouseMoved" {
			m["button"], m["clickCount"] = "left", 1
		}
		if err := c.d.send(ctx, c.d.tab, "Input.dispatchMouseEvent", m); err != nil {
			return err
		}
	}
	return nil
}

var keyCodes = map[string]int{"Backspace": 8, "Tab": 9, "Enter": 13, "End": 35, "Home": 36, "ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Delete": 46}

func (c *inChromium) key(ctx context.Context, name, text string) error {
	m := map[string]any{"key": name, "code": name, "windowsVirtualKeyCode": keyCodes[name]}
	if name == "Enter" {
		m["text"] = "\r"
	}
	if name == "" {
		if r, _ := utf8.DecodeRuneInString(text); r > 0xffff { // no key has it: it comes from the system's own panel
			return c.d.send(ctx, c.d.tab, "Input.insertText", map[string]any{"text": text})
		}
		m = map[string]any{"key": text, "text": text}
		if u := strings.ToUpper(text)[0]; u == ' ' || u >= '0' && u <= '9' || u >= 'A' && u <= 'Z' {
			m["windowsVirtualKeyCode"] = int(u)
		}
	}
	for _, what := range []string{"keyDown", "keyUp"} {
		m["type"] = what
		if what == "keyUp" {
			delete(m, "text")
		}
		if err := c.d.send(ctx, c.d.tab, "Input.dispatchKeyEvent", m); err != nil {
			return err
		}
	}
	return nil
}

func (c *inChromium) file(ctx context.Context, selector, path string) error {
	m, err := c.d.call(ctx, c.d.tab, "Runtime.evaluate", map[string]any{"expression": fmt.Sprintf("document.querySelector(%q)", selector)})
	if err != nil {
		return err
	}
	return c.d.send(ctx, c.d.tab, "DOM.setFileInputFiles", map[string]any{"files": []string{path}, "objectId": m.Result.Result.ObjectID})
}

// hands is a browser that takes single keys and clicks.
type hands interface {
	driver
	mouse(ctx context.Context, x, y float64, ctrl bool) error
	key(ctx context.Context, name, text string) error
	file(ctx context.Context, selector, path string) error
}

// perform does acts. What a browser has no way to do is in the notes.
func perform(ctx context.Context, b hands, acts []act, file string) (notes []string, err error) {
	for _, a := range acts {
		switch a.do {
		case "click", "ctrl-click":
			if a.at == 0 {
				a.at = 0.5
			}
			at, err := b.eval(ctx, fmt.Sprintf("(()=>{const e=document.querySelector(%q);const r=e.getBoundingClientRect();return JSON.stringify([r.x+r.width*%g+scrollX,r.y+r.height/2+scrollY])})()", a.what, a.at))
			if err != nil {
				return notes, err
			}
			var p [2]float64
			if err := json.Unmarshal([]byte(at), &p); err != nil {
				return notes, fmt.Errorf("%s has no place: %q", a.what, at)
			}
			if err := b.mouse(ctx, p[0], p[1], a.do == "ctrl-click"); err != nil {
				return notes, err
			}
		case "type":
			for _, r := range a.what {
				if err := b.key(ctx, "", string(r)); err != nil {
					return notes, err
				}
			}
		case "key":
			if err := b.key(ctx, a.what, ""); err != nil {
				return notes, err
			}
		case "file":
			if err := b.file(ctx, a.what, file); err != nil {
				notes = append(notes, err.Error())
			}
		}
		b.wait(20 * time.Millisecond)
	}
	return notes, nil
}

func arrive(ctx context.Context, b hands, address string) error {
	if err := b.open(ctx, address); err != nil {
		return err
	}
	for range 100 {
		if v, err := b.eval(ctx, "location.href+' '+document.readyState"); err == nil && v == address+" complete" {
			return nil
		}
		b.wait(100 * time.Millisecond)
	}
	return fmt.Errorf("%s didn't load in 10 seconds", address)
}

// sent is what a form sent, with the boundary, which is random, by one name.
type sent struct{ Line, Type, Body string }

func whatWasSent(method, path, kind string, body []byte) sent {
	s := sent{method + " " + path, kind, string(body)}
	if _, p, err := mime.ParseMediaType(kind); err == nil && p["boundary"] != "" {
		s.Type = strings.ReplaceAll(kind, p["boundary"], "BOUNDARY")
		s.Body = strings.ReplaceAll(s.Body, p["boundary"], "BOUNDARY")
	}
	return s
}

// fields is what s has under each name.
func (s sent) fields() map[string][]string {
	out := map[string][]string{}
	pairs := func(q string) {
		for p := range strings.SplitSeq(q, "&") {
			if n, v, ok := strings.Cut(p, "="); ok {
				if u, err := url.QueryUnescape(n); err == nil {
					n = u
				}
				out[n] = append(out[n], v)
			}
		}
	}
	if _, q, ok := strings.Cut(s.Line, "?"); ok {
		pairs(q)
	}
	switch {
	case strings.HasPrefix(s.Type, "multipart/"):
		r := multipart.NewReader(strings.NewReader(s.Body), "BOUNDARY")
		for {
			p, err := r.NextRawPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			out[p.FormName()] = append(out[p.FormName()], strings.Join(append(p.Header["Content-Disposition"], append(p.Header["Content-Type"], string(b))...), " | "))
		}
	case strings.HasPrefix(s.Type, "text/plain"):
		for l := range strings.SplitSeq(s.Body, "\r\n") {
			if n, v, ok := strings.Cut(l, "="); ok {
				out[n] = append(out[n], v)
			}
		}
	default:
		pairs(s.Body)
	}
	return out
}

// compareSent says which fields differ, and counts those that are the same.
func compareSent(want, got []sent) (same, all int, differ []string) {
	if len(want) != len(got) {
		differ = append(differ, fmt.Sprintf("Chromium sent %d requests, Gomium %d", len(want), len(got)))
	}
	for i, w := range want {
		var g sent
		if i < len(got) {
			g = got[i]
		}
		wf, gf := w.fields(), g.fields()
		var names []string
		for n := range wf {
			names = append(names, n)
		}
		for n := range gf {
			if wf[n] == nil {
				names = append(names, n)
			}
		}
		slices.Sort(names)
		for _, n := range names {
			all++
			if slices.Equal(wf[n], gf[n]) {
				same++
			} else {
				differ = append(differ, fmt.Sprintf("%s: Chromium %q, Gomium %q", n, wf[n], gf[n]))
			}
		}
		if i < len(got) && w != g && len(differ) == 0 {
			differ = append(differ, fmt.Sprintf("the fields are the same, the bytes are not: Chromium %q, Gomium %q", w, g))
		}
		if i < len(got) && w.Type != g.Type {
			differ = append(differ, fmt.Sprintf("Content-Type: Chromium %q, Gomium %q", w.Type, g.Type))
		}
	}
	return same, all, differ
}

func TestFormsHere(t *testing.T) {
	rec := newRecord()
	srv, err := newServer(rec)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.answer = func(q *Seen) Answer {
		rec.add(q)
		html := []Header{{"Content-Type", "text/html; charset=utf-8"}}
		for _, p := range formPages {
			if q.Method == "GET" && q.Path == "/f/"+p.name {
				return Answer{200, html, "<!doctype html><title>" + p.name + "</title><style>body{font:14px Arial;margin:8px}p{margin:8px 0}</style>" + p.html}
			}
		}
		if strings.HasPrefix(q.Path, "/send") {
			return Answer{200, html, "<!doctype html><title>Sent</title><p>Thank you"}
		}
		return Answer{404, html, "no"}
	}
	cert, err := theCert()
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert.Leaf)
	dir := *save
	if dir == "" {
		dir = t.TempDir()
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "a file ü.txt")
	if err := os.WriteFile(file, []byte("in the file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return len(rec.Requests)
	}
	pages := slices.DeleteFunc(slices.Clone(formPages), func(p formPage) bool { return *only != "" && p.name != *only })
	var got [2]map[string][]sent
	var notes [2]map[string][]string
	bothBrowsers(t, dir, map[string]string{"localhost": srv.TLS.Addr().String()}, pool, func(ctx context.Context, i int, b hands, at string, _ *wiretap.Tap) error {
		got[i], notes[i] = map[string][]sent{}, map[string][]string{}
		for _, p := range pages {
			if err := arrive(ctx, b, "https://localhost/f/"+p.name); err != nil {
				return err
			}
			before := count()
			n, err := perform(ctx, b, p.fill, file)
			if err != nil {
				n = append(n, err.Error())
			}
			if err := b.picture(ctx, filepath.Join(at, p.name+".png")); err != nil {
				return err
			}
			if _, err := perform(ctx, b, p.send, file); err != nil {
				n = append(n, err.Error())
			}
			for begun := time.Now(); time.Since(begun) < 3*time.Second && (count() == before || time.Since(begun) < 500*time.Millisecond); {
				b.wait(50 * time.Millisecond)
				if p.none && time.Since(begun) > time.Second {
					break
				}
			}
			notes[i][p.name] = n
			rec.mu.Lock()
			for _, q := range rec.Requests[before:] {
				if q.Path != "/favicon.ico" {
					got[i][p.name] = append(got[i][p.name], whatWasSent(q.Method, q.Path, q.get("content-type"), q.Body))
				}
			}
			rec.mu.Unlock()
		}
		return nil
	})
	if t.Failed() {
		return
	}
	var out bytes.Buffer
	right, same, all := 0, 0, 0
	for _, p := range pages {
		if p.none != (len(got[0][p.name]) == 0) {
			t.Errorf("%s: the test is wrong: Chromium sent %q", p.name, got[0][p.name])
		}
		if n := notes[0][p.name]; n != nil {
			t.Errorf("%s: Chromium: %q", p.name, n)
		}
		s, a, differ := compareSent(got[0][p.name], got[1][p.name])
		same, all = same+s, all+a
		if len(differ) == 0 {
			right++
			fmt.Fprintf(&out, "%s: the same, %d fields\n", p.name, a)
			continue
		}
		fmt.Fprintf(&out, "%s: %d of %d fields the same\n", p.name, s, a)
		for _, d := range append(notes[1][p.name], differ...) {
			fmt.Fprintf(&out, "  %s\n", d)
		}
	}
	fmt.Fprintf(&out, "%d of %d forms and %d of %d fields the same\n", right, len(pages), same, all)
	t.Log("\n" + out.String())
	if err := os.WriteFile(filepath.Join(dir, "result.txt"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if right != len(pages) {
		t.Errorf("%d forms differ", len(pages)-right)
	}
}

// bothBrowsers runs run in Chromium (0) and then in Gomium (1).
func bothBrowsers(t *testing.T, dir string, route map[string]string, roots *x509.CertPool, run func(ctx context.Context, i int, b hands, dir string, tap *wiretap.Tap) error) (seen [2]*wiretap.Traffic) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	as, err := mode.Builtin().Mode("chromium162", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"chromium162", "gomium"} {
		at := filepath.Join(dir, name)
		if err := os.MkdirAll(at, 0o755); err != nil {
			t.Fatal(err)
		}
		tap := &wiretap.Tap{Route: route}
		var keys []byte
		do := func(b driver) error { return run(ctx, i, b.(hands), at, tap) }
		if i == 0 {
			keys, err = withChromium(ctx, as, tap, roots != nil, false, at, do)
		} else {
			keys, err = withGomium(ctx, tap, roots, at, do)
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if seen[i], err = keep(at, tap, keys); err != nil {
			t.Fatal(err)
		}
	}
	return seen
}

// liveForms are pages made for trying forms. Selenium's has a password field,
// which stays empty.
var liveForms = []struct {
	name, address, sends string
	fill                 []act
}{
	{"httpbin", "https://httpbin.org/forms/post", "https://httpbin.org/post", slices.Concat(
		in("[name=custname]", "Zoë Müller"), in("[name=custtel]", "+49 30 1234"), in("[name=custemail]", "someone@example.org"),
		[]act{click("[value=medium]"), click("[value=cheese]"), click("[value=mushroom]"), {do: "click", what: "[name=delivery]", at: 0.1}, typed("0230PM")},
		in("[name=comments]", "Ring twice"), []act{press("Enter"), typed("50% & more")})},
	{"selenium", "https://www.selenium.dev/selenium/web/web-form.html", "https://www.selenium.dev/selenium/web/submitted-form.html", slices.Concat(
		in("[name=my-text]", "Zoë Müller"), in("[name=my-textarea]", "one"), []act{press("Enter"), typed("two & 50%")},
		in("[name=my-datalist]", "Seattle"), []act{click("#my-check-2"), click("#my-radio-2"), {do: "click", what: "[name=my-range]", at: 0.8}},
		in("[name=my-date]", "12/24/2026"), []act{press("Tab")})},
}

func TestFormsLive(t *testing.T) {
	dir := *save
	if dir == "" {
		private := filepath.Join("..", "..", "..", "godeep-private")
		if _, err := os.Stat(private); err != nil {
			t.Fatalf("no %s for the captures: name a folder outside this repository with -args -save DIR", private)
		}
		dir = newFolder(t, filepath.Join(private, "captures", time.Now().Format("2006-01-02-")+"public-test-forms"))
	}
	for _, f := range liveForms {
		t.Run(f.name, func(t *testing.T) {
			at := filepath.Join(dir, f.name)
			seen := bothBrowsers(t, at, nil, nil, func(ctx context.Context, _ int, b hands, dir string, tap *wiretap.Tap) error {
				quiet := func() {
					for begun := time.Now(); time.Since(begun) < 20*time.Second && min(time.Since(tap.Last()), time.Since(begun)) < 2*time.Second; {
						b.wait(100 * time.Millisecond)
					}
				}
				if err := arrive(ctx, b, f.address); err != nil {
					return err
				}
				quiet()
				if _, err := perform(ctx, b, f.fill, ""); err != nil {
					return err
				}
				if err := b.picture(ctx, filepath.Join(dir, "1-filled-in.png")); err != nil {
					return err
				}
				if _, err := perform(ctx, b, []act{click("form button")}, ""); err != nil {
					return err
				}
				quiet()
				return b.picture(ctx, filepath.Join(dir, "2-sent.png"))
			})
			var got [2][]sent
			for i, tr := range seen {
				for _, e := range tr.Exchanges {
					if address, _, _ := strings.Cut(e.URL, "?"); address == f.sends {
						got[i] = append(got[i], whatWasSent(e.Method, e.URL, wiretap.Get(e.Headers, "content-type"), e.Body))
						t.Logf("browser %d: %s: the site answered %d", i, f.name, e.Status)
					}
				}
			}
			if len(got[0]) != 1 {
				t.Errorf("Chromium sent the form %d times", len(got[0]))
			}
			same, all, differ := compareSent(got[0], got[1])
			text := fmt.Sprintf("%d of %d fields the same\n%s\n", same, all, strings.Join(differ, "\n"))
			t.Log(text)
			if len(differ) > 0 {
				t.Error("the forms differ")
			}
			if err := os.WriteFile(filepath.Join(at, "result.txt"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Log("the captures are in", dir)
}
