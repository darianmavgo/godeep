package content

import (
	"fmt"
	"godeep/pkg/web/fetch"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// ownView is what works a document that Gomium has made to show a file: blink's
// ImageDocument, JSONDocument, MediaDocument and HTMLViewSourceDocument.
type ownView struct {
	kind string // "image", "json", "media" or "source"

	picture *dom.Node // or the video
	w, h    float64   // of the picture, 0 while that isn't known
	full    bool      // it was clicked, to be seen in its own size
	shrunk  bool      // it has been made to fit

	box, text *dom.Node // "Pretty-print" or "Line wrap", or what scrolls the picture; and the text, or the table of lines
	raw       string    // as it came
	pretty    bool      // text is in order, or wrapped
}

// ShowAnswer sets o up for an answer and returns the markup of its document.
func (o *Options) ShowAnswer(h http.Header, docURL string, body []byte) (markup string) {
	ct := fetch.ContentType(h)
	markup, o.Charset = DocumentMarkup(ct, docURL, body)
	o.Header, o.view, o.mime = h, nil, ""
	if _, own := Markup(ct, docURL, body); own {
		o.mime = documentType(ct, body)
		o.Header = nil // its rules aren't for Gomium's own way to show a file
		switch mt := documentType(ct, body); {
		case strings.HasPrefix(mt, "image/"):
			o.view = &ownView{kind: "image"}
			o.view.w, o.view.h = pictureSize(body)
		case isMediaDocument(mt):
			o.view = &ownView{kind: "media"}
		case strings.HasSuffix(mt, "json"):
			o.view = &ownView{kind: "json"}
		}
	}
	return markup
}

// find looks up the parts of the document that v works.
func (v *ownView) find(doc *dom.Node) {
	doc.Walk(func(n *dom.Node) {
		switch {
		case v.kind == "source":
			if n.Tag == "input" {
				v.box = n
			} else if n.Tag == "table" {
				v.text = n
			}
		case n.Tag == "img" || n.Tag == "video":
			v.picture = n
		case n.Tag == "pre":
			if len(n.Children) == 1 {
				v.text = n.Children[0]
				v.raw = v.text.Text
			}
		case n.ShadowRoot != nil && v.kind == "json":
			v.box = n.ShadowRoot.First("input")
		case n.ShadowRoot != nil:
			v.box = n.ShadowRoot.First("div")
		}
	})
}

// workView brings the document of a file up to date with the window and with its
// box, before a layout.
func (p *Page) workView() {
	v := p.own
	if v == nil {
		return
	}
	switch v.kind {
	case "image":
		p.fitPicture()
	case "source":
		if v.box == nil || v.text == nil || v.box.HasAttr("checked") == v.pretty {
			return
		}
		if v.pretty = !v.pretty; v.pretty {
			v.text.SetAttr("class", "line-wrap")
		} else {
			v.text.SetAttr("class", "")
		}
		p.Changed()
	case "json":
		if v.box == nil || v.text == nil || v.box.HasAttr("checked") == v.pretty {
			return
		}
		v.pretty = !v.pretty
		v.text.Text = v.raw
		if v.pretty {
			if s, ok := prettyJSON(v.raw); ok {
				v.text.Text = s
			}
		}
		p.Changed()
	}
}

// pictureScale is what makes the picture fit in the window.
func (p *Page) pictureScale() float64 {
	w, h, _, _ := p.Viewport()
	return min(w/p.own.w, h/p.own.h)
}

// fitPicture gives the picture the size of the window if it is larger, unless it
// was clicked.
func (p *Page) fitPicture() {
	v := p.own
	if v.picture == nil || v.w <= 0 || v.h <= 0 {
		return
	}
	set := func(w, h float64) {
		ws, hs := fmt.Sprint(math.Trunc(w)), fmt.Sprint(math.Trunc(h))
		if v.picture.Get("width") != ws || v.picture.Get("height") != hs {
			v.picture.SetAttr("width", ws)
			v.picture.SetAttr("height", hs)
			p.Changed()
		}
	}
	switch scale := p.pictureScale(); {
	case scale < 1 && !v.full:
		v.shrunk = true
		set(max(v.w*scale, 1), max(v.h*scale, 1))
	case v.shrunk:
		set(v.w, v.h)
	}
}

// pictureCursor is the mouse over the picture: what a click does.
func (p *Page) pictureCursor(n *dom.Node) string {
	v := p.own
	switch {
	case v == nil || v.kind != "image" || n == nil || n != v.picture || v.w <= 0 || p.pictureScale() >= 1:
		return ""
	case v.full:
		return "zoom-out"
	}
	return "zoom-in"
}

// zoomPicture is a click on the picture: it shows that in its own size, with
// what was clicked in the middle, or makes it fit again.
func (p *Page) zoomPicture(n *dom.Node, docX, docY float64) bool {
	if p.pictureCursor(n) == "" {
		return false
	}
	v, scale := p.own, p.pictureScale()
	x, y, _, _, _ := p.Rect(n)
	x, y = docX-p.scrollX-x, docY-p.scrollY-y
	v.full = !v.full
	p.fitPicture()
	if p.LayoutBox(p.viewportW, p.lastFocused); v.full {
		w, h, _, _ := p.Viewport()
		p.ScrollElement(v.box, max(math.Trunc(x/scale-w/2), 0), max(math.Trunc(y/scale-h/2), 0))
	}
	return true
}

// playView is the space bar in the document of a video or sound.
func (p *Page) playView(focused *dom.Node, ev KeyInputEvent) bool {
	if focused != nil || ev.Text != " " || p.own == nil || p.own.kind != "media" || p.Runtime == nil {
		return false
	}
	if !ev.Again {
		_ = p.Runtime.Eval(`{ const v = document.querySelector("video"); if (v.paused) v.play().catch(() => {}); else v.pause(); }`, "media document")
	}
	return true
}

// autoplays reports whether something in doc plays by itself. The page's
// scripting works that, also where the page has no script.
func autoplays(doc *dom.Node) (yes bool) {
	doc.Walk(func(n *dom.Node) {
		if (n.Tag == "video" || n.Tag == "audio") && n.HasAttr("autoplay") {
			yes = yes || n.Get("src") != "" || n.First("source") != nil
		}
	})
	return yes
}

// prettyJSON lays s out as blink's JSONValue::ToPrettyJSONString does. ok is
// false if it isn't JSON.
func prettyJSON(s string) (string, bool) {
	r := jsonReader{s: s}
	v, ok := r.value(0)
	if r.space(); !ok || r.at != len(s) {
		return "", false
	}
	var b strings.Builder
	v.write(&b, 0)
	b.WriteByte('\n')
	return b.String(), true
}

// jsonValue is a piece of JSON. A string is kept as it is written out.
type jsonValue struct {
	kind  byte // '{', '[', '"', or 0 for what is on one line and has no quotes
	text  string
	names []string
	list  []*jsonValue
}

func (v *jsonValue) write(b *strings.Builder, depth int) {
	line := func(depth int) {
		b.WriteByte('\n')
		for range depth {
			b.WriteString("  ")
		}
	}
	switch v.kind {
	case '{':
		b.WriteByte('{')
		for i, k := range v.list {
			if i > 0 {
				b.WriteByte(',')
			}
			line(depth + 1)
			b.WriteString(v.names[i])
			b.WriteString(": ")
			k.write(b, depth+1)
		}
		if len(v.list) == 0 {
			b.WriteByte('\n')
		}
		line(depth)
		b.WriteByte('}')
	case '[':
		b.WriteByte('[')
		for i, k := range v.list {
			switch { // what follows a number stays on its line
			case i == 0 && k.kind != 0:
				line(depth + 1)
			case i > 0 && v.list[i-1].kind != 0:
				b.WriteByte(',')
				line(depth + 1)
			case i > 0:
				b.WriteString(", ")
			}
			k.write(b, depth+1)
		}
		if n := len(v.list); n > 0 && v.list[n-1].kind != 0 {
			line(depth)
		}
		b.WriteByte(']')
	default:
		b.WriteString(v.text)
	}
}

// jsonDepth is how deep blink's parser goes.
const jsonDepth = 1000

type jsonReader struct {
	s  string
	at int
}

func (r *jsonReader) space() {
	for r.at < len(r.s) && strings.IndexByte(" \t\r\n", r.s[r.at]) >= 0 {
		r.at++
	}
}

func (r *jsonReader) take(c byte) bool {
	if r.at < len(r.s) && r.s[r.at] == c {
		r.at++
		return true
	}
	return false
}

func (r *jsonReader) value(depth int) (v *jsonValue, ok bool) {
	r.space()
	if r.at == len(r.s) || depth > jsonDepth {
		return nil, false
	}
	v = &jsonValue{}
	switch c := r.s[r.at]; c {
	case '"':
		v.kind = c
		v.text, ok = r.quoted()
		return v, ok
	case '{', '[':
		if depth == jsonDepth {
			return nil, false
		}
		v.kind = c
		r.at++
		end, known := byte(c+2), map[string]int{}
		if r.space(); r.take(end) {
			return v, true
		}
		for {
			name := ""
			if c == '{' {
				if r.space(); r.at == len(r.s) || r.s[r.at] != '"' {
					return nil, false
				}
				if name, ok = r.quoted(); !ok {
					return nil, false
				}
				if r.space(); !r.take(':') {
					return nil, false
				}
			}
			k, ok := r.value(depth + 1)
			if !ok {
				return nil, false
			}
			if i, again := known[name]; c == '{' && again {
				v.list[i] = k // the last one counts, in the place of the first
			} else {
				known[name] = len(v.list)
				v.names, v.list = append(v.names, name), append(v.list, k)
			}
			if r.space(); r.take(end) {
				return v, true
			}
			if !r.take(',') {
				return nil, false
			}
		}
	}
	for _, word := range []string{"true", "false", "null"} {
		if strings.HasPrefix(r.s[r.at:], word) {
			r.at += len(word)
			v.text = word
			return v, true
		}
	}
	v.text, ok = r.number()
	return v, ok
}

func (r *jsonReader) number() (string, bool) {
	from := r.at
	digits := func() bool {
		start := r.at
		for r.at < len(r.s) && r.s[r.at] >= '0' && r.s[r.at] <= '9' {
			r.at++
		}
		return r.at > start
	}
	r.take('-')
	if !r.take('0') && !digits() {
		return "", false
	}
	if r.take('.') && !digits() {
		return "", false
	}
	if r.take('e') || r.take('E') {
		if !r.take('+') {
			r.take('-')
		}
		if !digits() {
			return "", false
		}
	}
	f, err := strconv.ParseFloat(r.s[from:r.at], 64)
	if a := math.Abs(f); a >= 1e18 && a < 1e21 { // scripts write these out
		return strconv.FormatFloat(f, 'e', -1, 64), err == nil
	}
	return value.NumberToString(f), err == nil
}

// quoted reads a string, and returns it as blink writes it.
func (r *jsonReader) quoted() (string, bool) {
	var b strings.Builder
	b.WriteByte('"')
	r.at++
	hex := func() (rune, bool) {
		if !strings.HasPrefix(r.s[r.at:], `\u`) || len(r.s) < r.at+6 {
			return 0, false
		}
		n, err := strconv.ParseUint(r.s[r.at+2:r.at+6], 16, 16)
		r.at += 6
		return rune(n), err == nil
	}
	for r.at < len(r.s) {
		c, size := utf8.DecodeRuneInString(r.s[r.at:])
		switch {
		case c == '"':
			r.at++
			b.WriteByte('"')
			return b.String(), true
		case c < ' ':
			return "", false
		case c == '\\' && strings.HasPrefix(r.s[r.at:], `\u`):
			var ok bool
			if c, ok = hex(); !ok {
				return "", false
			}
			if utf16.IsSurrogate(c) {
				low, ok := hex()
				if c = utf16.DecodeRune(c, low); !ok || c == utf8.RuneError {
					return "", false
				}
			}
		case c == '\\':
			if r.at++; r.at == len(r.s) {
				return "", false
			}
			i := strings.IndexByte(`"\/bfnrt`, r.s[r.at])
			if i < 0 {
				return "", false
			}
			c = rune("\"\\/\b\f\n\r\t"[i])
			r.at++
		default:
			r.at += size
		}
		switch i := strings.IndexRune("\"\\\b\f\n\r\t", c); {
		case i >= 0:
			b.WriteByte('\\')
			b.WriteByte(`"\bfnrt`[i])
		case c < ' ' || c == '<' || c == '>':
			fmt.Fprintf(&b, `\u%04X`, c)
		default:
			b.WriteRune(c)
		}
	}
	return "", false
}

// Opened is when the page was opened.
func (p *Page) Opened() time.Time { return p.opened }
