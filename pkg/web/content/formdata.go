package content

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/forms"
)

// formEntry is what a control of a form sends.
type formEntry struct {
	name, value string // of a file, its name
	file        *formFile
}

type formFile struct {
	kind string
	data []byte
}

// formEntries is what a form sends, in the order of the document.
type formEntries []formEntry

// Encode is the entries as application/x-www-form-urlencoded, in an encoding.
func (l formEntries) Encode(charset string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	write := func(s string) {
		for _, c := range []byte(encodeAs(charset, crlf(s), func(s string) string { return s })) {
			switch {
			case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '*', c == '-', c == '.', c == '_':
				b.WriteByte(c)
			case c == ' ':
				b.WriteByte('+')
			default:
				b.Write([]byte{'%', hex[c>>4], hex[c&15]})
			}
		}
	}
	for i, e := range l {
		if i > 0 {
			b.WriteByte('&')
		}
		write(e.name)
		b.WriteByte('=')
		write(e.value)
	}
	return b.String()
}

// crlf makes every line end a CR and an LF.
func crlf(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
}

// formCharset is the encoding that a form sends in.
func (p *Page) formCharset(form *dom.Node) string {
	name := ""
	for _, label := range strings.FieldsFunc(form.Get("accept-charset"), func(r rune) bool { return strings.ContainsRune(" \t\n\f\r,", r) }) {
		if _, name = lookup(label); name != "" {
			break
		}
	}
	if name == "" {
		name = p.charset
	}
	if name == "" || strings.HasPrefix(name, "UTF-16") || name == "replacement" {
		return "UTF-8"
	}
	return name
}

// FormRequest is what sending a form asks for: an address to go to, or if post
// isn't nil what to post. Both are zero if there is nowhere to send it,
// or the page's own policy forbids it.
func (p *Page) FormRequest(form, submitter *dom.Node) (to string, post *FormSubmission) {
	to, post = p.formRequest(form, submitter)
	at := to
	if post != nil {
		at = post.URL
	}
	u, err := url.Parse(at)
	if at == "" || err != nil {
		return to, post
	}
	if p.csp.Upgrades() {
		u = fetch.Upgraded(u)
		if post != nil {
			post.URL = u.String()
		} else {
			to = u.String()
		}
	}
	if p.allowed(p.csp, fetch.CSPUse{Directive: "form-action", URL: u}, p.askedAt(nil)) != nil {
		return "", nil
	}
	return to, post
}

func (p *Page) formRequest(form, submitter *dom.Node) (to string, post *FormSubmission) {
	attr := func(name string) string {
		if submitter != nil {
			if v, ok := submitter.Attr["form"+name]; ok {
				return strings.TrimSpace(v)
			}
		}
		return strings.TrimSpace(form.Get(name))
	}
	action := attr("action")
	if action == "" {
		action = p.URL
	}
	abs, err := p.Resolve(action)
	if err != nil {
		return "", nil
	}
	charset := p.formCharset(form)
	vals := p.collectFormValues(form, submitter)
	for i := range vals {
		if isCharset(vals[i].name) && (vals[i].value == "" || vals[i].value == "UTF-8") {
			vals[i].value = charset
		}
	}
	if isJavaScript(abs) { // it is run, and nothing is sent
		return abs, nil
	}
	if !strings.EqualFold(attr("method"), http.MethodPost) {
		u, err := url.Parse(abs)
		if err != nil {
			return "", nil
		}
		u.RawQuery, u.ForceQuery = vals.Encode(charset), true // also if nothing is sent
		return u.String(), nil
	}
	from := p.Referral(abs, form)
	post = &FormSubmission{URL: abs, Method: http.MethodPost, Referrer: from.Referrer, Origin: from.Origin, From: from}
	same := func(s string) string { return s }
	var b, told strings.Builder
	files := false
	switch strings.ToLower(attr("enctype")) {
	case "text/plain":
		post.ContentType = "text/plain"
		if !strings.EqualFold(strings.TrimSpace(form.Get("method")), http.MethodPost) { // only the button says POST: Chromium writes it like an address
			b.WriteString(vals.Encode(charset))
			break
		}
		for _, e := range vals {
			b.WriteString(encodeAs(charset, crlf(e.name+"="+e.value), same) + "\r\n")
		}
	case "multipart/form-data":
		boundary := "----WebKitFormBoundary" + rand.Text()[:16]
		post.ContentType = "multipart/form-data; boundary=" + boundary
		quoted := strings.NewReplacer("\r", "%0D", "\n", "%0A", `"`, "%22")
		at := 0
		for _, e := range vals {
			b.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quoted.Replace(encodeAs(charset, crlf(e.name), same)) + "\"")
			if e.file != nil {
				b.WriteString("; filename=\"" + quoted.Replace(encodeAs(charset, e.value, same)) + "\"\r\nContent-Type: " + e.file.kind + "\r\n\r\n")
				told.WriteString(b.String()[at:]) // the tools don't get what is in the file
				b.Write(e.file.data)
				at, files = b.Len(), true
				b.WriteString("\r\n")
				continue
			}
			b.WriteString("\r\n\r\n")
			b.WriteString(encodeAs(charset, crlf(e.value), same) + "\r\n")
		}
		b.WriteString("--" + boundary + "--\r\n")
		if told.WriteString(b.String()[at:]); files {
			post.Mixed = []byte(told.String())
		}
	default:
		post.ContentType = "application/x-www-form-urlencoded"
		b.WriteString(vals.Encode(charset))
	}
	post.Body = []byte(b.String())
	return "", post
}

// collectFormValues finds what form sends: what its controls hold, unless a
// script changes that at the event formdata.
func (p *Page) collectFormValues(form, submitter *dom.Node) formEntries {
	if p.Runtime == nil || p.JSDOM == nil {
		out, _ := p.controlValues(form, submitter)
		return out
	}
	v, _ := p.Runtime.Call("__sent", p.JSDOM.ID(form), p.JSDOM.ID(submitter))
	list, _ := v.([]any)
	out := formEntries{}
	for i, e := range list {
		e, _ := e.([]any)
		if len(e) < 2 {
			continue
		}
		name, _ := e[0].(string)
		value, _ := e[1].(string)
		entry := formEntry{name: name, value: value}
		if len(e) > 3 {
			kind, _ := e[2].(string)
			if kind == "" {
				kind = "application/octet-stream"
			}
			buf := p.Runtime.V8().NewArrayBuffer(make([]byte, toIntAny(e[3])))
			_, _ = p.Runtime.Call("__sentFile", i, buf)
			entry.file = &formFile{kind: kind, data: bufferBytes(buf)}
		}
		out = append(out, entry)
	}
	return out
}

// controlValues finds what the controls of form send. fields has the field that
// an entry is a file of.
func (p *Page) controlValues(form, submitter *dom.Node) (out formEntries, fields map[int]*dom.Node) {
	fields = map[int]*dom.Node{}
	add := func(name, value string) { out = append(out, formEntry{name: name, value: value}) }
	direction := func(n *dom.Node) { // dirname asks for it
		if as := n.Get("dirname"); as != "" {
			add(as, css.DirectionOf(n))
		}
	}
	top := form
	for top.Parent != nil {
		top = top.Parent
	}
	top.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || n.NS != "" {
			return
		}
		switch n.Tag {
		case "input", "textarea", "button", "select":
		default:
			if !n.IsField() {
				return
			}
		}
		if forms.Form(n) != form || forms.Disabled(n) {
			return
		}
		for up := n.Parent; up != nil; up = up.Parent {
			if up.Tag == "datalist" {
				return
			}
		}
		name := n.Get("name")
		if n.IsField() {
			fields[len(out)] = n
			add(name, "")
			return
		}
		if n.Tag == "input" && forms.Type(n) == "image" && n == submitter {
			if name != "" {
				name += "."
			}
			add(name+"x", strconv.Itoa(p.imageAt[0]))
			add(name+"y", strconv.Itoa(p.imageAt[1]))
			return
		}
		if name == "" {
			return
		}
		switch n.Tag {
		case "input":
			switch forms.Type(n) {
			case "checkbox", "radio":
				if n.HasAttr("checked") {
					if n.HasAttr("value") {
						add(name, n.Get("value"))
					} else {
						add(name, "on")
					}
				}
			case "submit":
				if n == submitter {
					add(name, n.Get("value"))
					direction(n)
				}
			case "button", "reset", "image":
			case "file":
				fields[len(out)] = n
				out = append(out, formEntry{name: name, file: &formFile{kind: "application/octet-stream"}})
			case "text", "search", "tel", "url", "email", "hidden", "password":
				if forms.Type(n) == "hidden" && isCharset(name) {
					add(name, "UTF-8") // or what the form is sent in
				} else {
					add(name, forms.Value(n))
				}
				direction(n)
			default:
				add(name, forms.Value(n))
			}
		case "textarea":
			v := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(nodeValue(n))
			if strings.EqualFold(n.Get("wrap"), "hard") {
				v = hardWrapped(v, columns(n))
			}
			add(name, v)
			direction(n)
		case "button":
			if n == submitter {
				add(name, n.Get("value"))
			}
		case "select":
			for _, v := range selected(n) {
				add(name, v)
			}
		}
	})
	return out, fields
}

// selected is the values of the options that sel sends.
func selected(sel *dom.Node) []string {
	var out []string
	for _, o := range sel.Options() {
		if o.HasAttr("selected") && !dom.OptionOff(o) {
			out = append(out, dom.OptionValue(o))
		}
	}
	return out
}

// isCharset reports whether a hidden field of this name sends the encoding.
func isCharset(name string) bool {
	return len(name) == len("_charset_") && strings.EqualFold(name, "_charset_")
}

// columns is how many characters wide a text area is.
func columns(n *dom.Node) int {
	digits := strings.TrimPrefix(strings.TrimLeft(n.Get("cols"), " \t\n\f\r"), "+")
	end := 0
	for end < len(digits) && digits[end] >= '0' && digits[end] <= '9' {
		end++
	}
	if v, err := strconv.Atoi(digits[:end]); err == nil && v > 0 {
		return v
	}
	return 20
}

// hardWrapped breaks the lines of s that are longer than cols characters, after
// a space if there is one. Spaces at the end of a line hang over.
func hardWrapped(s string, cols int) string {
	var out strings.Builder
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			out.WriteByte('\n')
		}
		for l := []rune(line); len(l) > 0; {
			at := len(l)
			if at > cols {
				at = cols
				if l[at] != ' ' {
					for k := cols; k > 0; k-- {
						if l[k-1] == ' ' {
							at = k
							break
						}
					}
				}
				for at < len(l) && l[at] == ' ' {
					at++
				}
			}
			out.WriteString(string(l[:at]))
			if l = l[at:]; len(l) > 0 {
				out.WriteByte('\n')
			}
		}
	}
	return out.String()
}
