package content

import (
	"fmt"
	"strings"

	"golang.org/x/net/html/atom"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/html"
)

// The markup that scripts stream into the page (streamHTML and the others). It
// is parsed here, and js/prelude/47_sethtml.js puts it into the page node by
// node, so that scripts, custom elements and the Sanitizer have their turn.

// markupStream numbers the nodes that it parses, from 1; 0 is the place that
// everything goes into.
type markupStream struct {
	in    *html.Stream
	last  int
	ended map[*html.Node]bool // scripts whose end tag has come
	out   []any
}

// markupHost serves the scripts:
//
//	open, namespace, tag, whether a form is around it, whether scripts run there, whether it is in quirks mode → the number of a stream
//	write, stream, text, whether it is the last → what to do, each a list:
//	  "e", node, parent, the node it goes before or 0, namespace, tag, names and values of attributes
//	  "t" and "c", node, parent, before, text of a text or a comment, or more of it
//	  "p", node, parent, before, data, target of a processing instruction
//	  "m", node, parent, before: it moves there
//	  "a", node, names and values of attributes
//	  "/", script: its end tag has come
//	drop, stream
//	spend, node of the page: a script that never runs
//	trusted → whether plain texts are not wanted (Trusted Types)
//	untrusted, why, where it is used, text → whether one may be used all the same
//	policy, name, whether there is one of that name → "" if it may be made, or else "no", or "again" if the name is why
func (p *Page) markupHost(a []any) any {
	switch a[0] {
	case "open":
		tag := fmt.Sprint(a[2])
		in := &html.Node{Type: html.ElementNode, Namespace: fmt.Sprint(a[1]), Data: tag, DataAtom: atom.Lookup([]byte(tag))}
		if a[3] == true {
			(&html.Node{Type: html.ElementNode, Data: "form", DataAtom: atom.Form}).AppendChild(in)
		}
		if p.markup == nil {
			p.markup = map[int]*markupStream{}
		}
		p.markups++
		p.markup[p.markups] = &markupStream{in: html.NewFragmentStream(in, !p.noJS && a[4] == true, a[5] == true), ended: map[*html.Node]bool{}}
		return p.markups
	case "write":
		s := p.markup[toIntAny(a[1])]
		if s == nil {
			return []any{}
		}
		s.out = []any{}
		_ = s.in.Write(fmt.Sprint(a[2]), a[3] == true) // what went wrong ends it
		s.grown(s.in.Root(), 0)
		return s.out
	case "drop":
		delete(p.markup, toIntAny(a[1]))
	case "trusted":
		return p.csp.TrustedTypes()
	case "untrusted":
		text := fmt.Sprint(a[3])
		if fmt.Sprint(a[2]) == "Function" { // without how the text began
			if _, rest, ok := strings.Cut(text, " anonymous("); ok {
				text = "(" + rest
			}
		}
		sample := fmt.Sprint(a[2]) + "|" + fetch.Sample(text)
		blocked, seen := p.csp.AllowUntrusted(fmt.Sprint(a[1]), sample)
		defer p.against("trustedtype-sink-violation", blocked, seen)
		return p.violated(p.askedAt(nil))(blocked, seen) == nil
	case "policy":
		blocked, seen := p.csp.AllowPolicy(fmt.Sprint(a[1]), a[2] == true)
		defer p.against("trustedtype-policy-violation", blocked, seen)
		if p.violated(p.askedAt(nil))(blocked, seen) == nil {
			return ""
		} else if a[2] == true && strings.Contains(blocked.Message(), "already exists") {
			return "again"
		}
		return "no"
	case "spend":
		if n := p.JSDOM.Node(toIntAny(a[1])); n != nil && n.Type == dom.TypeElement {
			n.Spent = true
		}
	}
	return nil
}

// grown finds what is new in from, whose number is to.
func (s *markupStream) grown(from *html.Node, to int) {
	do := func(what ...any) { s.out = append(s.out, what) }
	for c := from.FirstChild; c != nil; c = c.NextSibling {
		n, old := c.Copy.(int)
		if !old {
			s.last++
			n = s.last
			c.Copy, c.CopyIn = n, from
		}
		switch c.Type {
		case html.ElementNode:
			if !old {
				do("e", n, to, before(c), c.Namespace, c.Data, attributes(c.Attr))
			} else if len(c.Attr) > c.Copied {
				do("a", n, attributes(c.Attr[c.Copied:]))
			}
			c.Copied = len(c.Attr)
		case html.TextNode, html.CommentNode:
			kind := "t"
			if c.Type == html.CommentNode {
				kind = "c"
				if len(c.Attr) > 0 && !old {
					do("p", n, to, before(c), c.Data, c.Attr[0].Key)
					c.Copied, c.CopyIn = len(c.Data), from
					continue
				}
			}
			if old && c.CopyIn != from {
				do("m", n, to, before(c))
			}
			if !old || len(c.Data) > c.Copied {
				do(kind, n, to, before(c), c.Data[c.Copied:])
			}
			c.Copied, c.CopyIn = len(c.Data), from
			continue
		default:
			continue
		}
		if c.CopyIn != from {
			do("m", n, to, before(c))
			c.CopyIn = from
		}
		s.grown(c, n)
		if c.DataAtom == atom.Script && !s.ended[c] && !s.in.Open(c) {
			s.ended[c] = true
			do("/", n)
		}
	}
}

// before is the number of the node behind c that is in the page already.
func before(c *html.Node) int {
	for n := c.NextSibling; n != nil; n = n.NextSibling {
		if k, ok := n.Copy.(int); ok && n.CopyIn == c.Parent {
			return k
		}
	}
	return 0
}

func attributes(l []html.Attribute) []any {
	out := make([]any, 0, 2*len(l))
	for _, a := range l {
		k := a.Key
		if a.Namespace != "" {
			k = a.Namespace + ":" + k
		}
		out = append(out, k, a.Val)
	}
	return out
}
