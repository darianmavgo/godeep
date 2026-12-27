package content

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/fetch"
)

// The header Speculation-Rules names files with speculation rules, as
// Chromium's speculation_rules_header.cc and speculation_rule_loader.cc have it.

// loadRules downloads the files that the header of the document names. Only the
// page of a tab has rules.
func (p *Page) loadRules() {
	header := strings.Join(p.arrival.Values("Speculation-Rules"), ", ")
	if header == "" || p.iframeDepth > 0 || p.fetcher == nil || p.Runtime == nil || !p.fetcher.Mode().Bool("speculation.rules") {
		return
	}
	names, wrong := stringList(header)
	d := p.docNow()
	valid := func(s string) *url.URL {
		if d.base == nil || s == "" {
			return nil
		}
		u, err := d.base.Parse(s)
		if err != nil || u.Host == "" {
			return nil
		}
		return u
	}
	for _, w := range wrong {
		if w.what != "" && valid(w.what) != nil {
			w.why += " However, " + strconv.Quote(w.what) + " appears to be a valid URL. You may need to enclose it in quotation marks."
		}
		p.AddConsole("warn", w.why)
	}
	for _, name := range names {
		u := valid(name)
		if u == nil {
			p.AddConsole("warn", `URL "`+name+`" found in Speculation-Rules header is invalid.`)
			continue
		}
		u.User = nil
		p.loadRuleFile(d, u)
	}
}

func (p *Page) loadRuleFile(d docInfo, u *url.URL) {
	ctx, rt := p.loading(), p.Runtime
	u, err := p.secured(u, "speculationrules")
	if err != nil {
		return
	}
	h := http.Header{"Accept": {"*/*"}}
	if p.origin != "" {
		h.Set("Origin", p.origin)
	}
	if from := d.referrerFor(u); from != "" {
		h.Set("Referer", from)
	}
	p.spawn(func(context.Context) {
		begun, steps := time.Now(), &steps{}
		res, err := p.do(steps.watch(ctx), fetch.Request{Method: http.MethodGet, URL: u.String(), Header: h, Credentials: "same-origin",
			InitiatorOrigin: p.initiator(), Mode: "cors", Dest: "speculationrules", Priority: "rules_file"})
		p.timed(u.String(), "other", begun, res, steps)
		rt.Post(func() {
			switch {
			case err != nil || res.StatusCode >= 400:
				why, status := "net::ERR_FAILED", ""
				if res != nil && res.StatusCode != 0 {
					status = "; HTTP status " + strconv.Itoa(res.StatusCode)
				}
				p.AddConsole("warn", "Load failed or canceled ("+why+status+`) for rule set requested from "`+u.String()+`" found in Speculation-Rules header.`)
				return
			case len(res.Body) == 0:
				p.AddConsole("warn", `Received a response with no data for rule set "`+u.String()+`" found in Speculation-Rules header.`)
				return
			}
			if t, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); t != "application/speculationrules+json" {
				p.AddConsole("warn", `Received a response with invalid MIME type "`+t+`" for the rule set requested from "`+u.String()+`" found in the Speculation-Rules header.`)
				return
			}
			p.takeRules(nil, string(res.Body), res.URL, res.Request)
		})
	})
}

// namesRules reports whether the document can have speculation rules from its
// header, for which it needs the scripts' engine.
func namesRules(h http.Header, depth int) bool {
	return depth == 0 && h.Get("Speculation-Rules") != ""
}

type badItem struct{ why, what string }

// stringList reads a list of strings (RFC 9651). A list that isn't one has no
// strings at all; other things in one are skipped.
func stringList(s string) (out []string, wrong []badItem) {
	whole := strings.TrimSpace(s)
	broken := func() ([]string, []badItem) {
		return nil, []badItem{{"Cannot parse Speculation-Rules header value.", whole}}
	}
	quoted := func(s string) (string, string, bool) { // after the first mark
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			switch c := s[i]; {
			case c == '"':
				return b.String(), s[i+1:], true
			case c == '\\':
				if i++; i == len(s) || s[i] != '"' && s[i] != '\\' {
					return "", "", false
				}
				b.WriteByte(s[i])
			case c < 0x20 || c > 0x7e:
				return "", "", false
			default:
				b.WriteByte(c)
			}
		}
		return "", "", false
	}
	const other = "Only strings are valid in Speculation-Rules header value and inner lists are ignored."
	for s = whole; s != ""; {
		switch c := s[0]; {
		case c == '"':
			v, rest, ok := quoted(s[1:])
			if !ok {
				return broken()
			}
			out, s = append(out, v), rest
		case c == '(':
			end := strings.IndexByte(s, ')')
			if end < 0 {
				return broken()
			}
			wrong, s = append(wrong, badItem{other, ""}), s[end+1:]
		case c == '*' || c|0x20 >= 'a' && c|0x20 <= 'z':
			end := strings.IndexFunc(s, func(r rune) bool {
				return r > 0x7e || !strings.ContainsRune("!#$%&'*+-.^_`|~:/", r) && (r < '0' || r > '9') && (r|0x20 < 'a' || r|0x20 > 'z')
			})
			if end < 0 {
				end = len(s)
			}
			wrong, s = append(wrong, badItem{other, s[:end]}), s[end:]
		default:
			return broken()
		}
		for strings.HasPrefix(s, ";") { // parameters say nothing here
			s = strings.TrimLeft(s[1:], " ")
			for s != "" && s[0] != ';' && s[0] != ',' && s[0] != ' ' && s[0] != '\t' {
				if s[0] != '"' {
					s = s[1:]
					continue
				}
				_, rest, ok := quoted(s[1:])
				if !ok {
					return broken()
				}
				s = rest
			}
		}
		if s = strings.TrimLeft(s, " \t"); s == "" {
			break
		}
		if s[0] != ',' {
			return broken()
		}
		if s = strings.TrimLeft(s[1:], " \t"); s == "" {
			return broken()
		}
	}
	return out, wrong
}
