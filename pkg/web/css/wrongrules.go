package css

import "strings"

// WrongRule is a rule of a Source that counts for nothing: an @import that comes too
// late or a @property that says something wrong. The tools have issues for those.
type WrongRule struct {
	Import bool
	Of     string // what of a @property is wrong: "name", "syntax", "inherits" or "initial-value"
	Value  string // of that descriptor
	Given  bool   // it has one
	At     int
}

func (r *sourceReader) wrong(w WrongRule) { r.sheet.Wrong = append(r.sheet.Wrong, w) }

// written is where at starts, without the space and the comments before it.
func (r *sourceReader) written(at Span) int {
	for i := at.From; i < at.To; {
		if isSpace(r.s[i]) {
			i++
		} else if n := r.comment(i); n > i {
			i = min(n, at.To)
		} else {
			return i
		}
	}
	return at.To
}

// wrongProperty looks at k, a @property rule whose descriptors are read.
func (r *sourceReader) wrongProperty(k *SourceRule) {
	from := r.written(k.Head)
	head := r.s[from:k.Head.To]
	name, rest := syntaxWord(head)
	if !strings.HasPrefix(name, "--") || len(name) < 3 {
		r.wrong(WrongRule{Of: "name", At: from})
		return
	}
	if rest = strings.TrimSpace(stripComments(rest)); rest != "" {
		r.wrong(WrongRule{Of: "name", At: from + strings.LastIndex(head, rest)})
		return
	}
	said := func(of string) {
		w := WrongRule{Of: of, At: from}
		for _, p := range k.Props {
			if !p.Off && strings.EqualFold(p.Name, of) {
				w.At, w.Value, w.Given = p.At.From, p.Value, true
			}
		}
		r.wrong(w)
	}
	d := ReadPropertyRule(name, stripComments(k.Body.Of(r.s)))
	if d.Syntax == nil {
		said("syntax")
	}
	if d.Inherits == "" {
		said("inherits")
	}
	if d.Syntax != nil {
		if _, err := NewProperty(*d.Syntax, true, d.Initial); err != nil {
			said("initial-value")
		}
	}
}
