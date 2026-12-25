package content

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/forms"
	"godeep/pkg/web/layout"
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
			if v := strings.TrimSpace(submitter.Get("form" + name)); v != "" {
				return v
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
		if strings.EqualFold(vals[i].name, "_charset_") && vals[i].value == "" {
			vals[i].value = charset
		}
	}
	if !strings.EqualFold(attr("method"), http.MethodPost) {
		u, err := url.Parse(abs)
		if err != nil {
			return "", nil
		}
		u.RawQuery = vals.Encode(charset)
		return u.String(), nil
	}
	from := p.Referral(abs, form)
	post = &FormSubmission{URL: abs, Method: http.MethodPost, Referrer: from.Referrer, Origin: from.Origin, From: from}
	same := func(s string) string { return s }
	var b strings.Builder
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
		for _, e := range vals {
			b.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quoted.Replace(encodeAs(charset, crlf(e.name), same)) + "\"")
			if e.file != nil {
				b.WriteString("; filename=\"" + quoted.Replace(encodeAs(charset, e.value, same)) + "\"\r\nContent-Type: " + e.file.kind + "\r\n\r\n" + string(e.file.data) + "\r\n")
				continue
			}
			b.WriteString("\r\n\r\n")
			b.WriteString(encodeAs(charset, crlf(e.value), same) + "\r\n")
		}
		b.WriteString("--" + boundary + "--\r\n")
	default:
		post.ContentType = "application/x-www-form-urlencoded"
		b.WriteString(vals.Encode(charset))
	}
	post.Body = []byte(b.String())
	return "", post
}

// collectFormValues finds what the controls of form send.
func (p *Page) collectFormValues(form, submitter *dom.Node) formEntries {
	var out formEntries
	add := func(name, value string) { out = append(out, formEntry{name: name, value: value}) }
	direction := func(n *dom.Node) { // dirname asks for it
		as := n.Get("dirname")
		if as == "" {
			return
		}
		for up := n; up != nil; up = up.Parent {
			if d := strings.ToLower(up.Get("dir")); d == "rtl" || d == "ltr" {
				add(as, d)
				return
			}
		}
		add(as, "ltr")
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
			return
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
				}
			case "button", "reset", "image":
			case "file": // none is chosen
				out = append(out, formEntry{name: name, file: &formFile{kind: "application/octet-stream"}})
			case "text", "search", "tel", "url", "email", "hidden", "password":
				add(name, p.FieldValue(n))
				direction(n)
			default:
				add(name, p.FieldValue(n))
			}
		case "textarea":
			add(name, nodeValue(n))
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
	return out
}

// selected is the values of the options that sel sends.
func selected(sel *dom.Node) []string {
	value := func(o *dom.Node) string {
		if o.HasAttr("value") {
			return o.Get("value")
		}
		return strings.Join(strings.Fields(o.TextContent()), " ")
	}
	disabled := func(o *dom.Node) bool {
		return o.HasAttr("disabled") || o.Parent != nil && o.Parent.Tag == "optgroup" && o.Parent.HasAttr("disabled")
	}
	var out []string
	var first, last *dom.Node
	for _, o := range layout.Options(sel) {
		if first == nil && !disabled(o) {
			first = o
		}
		if o.HasAttr("selected") {
			last = o
			if !disabled(o) {
				out = append(out, value(o))
			}
		}
	}
	if sel.HasAttr("multiple") {
		return out
	}
	if last == nil {
		last = first
	}
	if last == nil || disabled(last) {
		return nil
	}
	return []string{value(last)}
}
