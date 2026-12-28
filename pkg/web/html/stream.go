package html

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	a "golang.org/x/net/html/atom"
)

// Stream parses a document that comes in parts. What there is of it so far is
// parsed as far as it is certain: a tag, a comment or the text of a script waits
// until all of it is there.
type Stream struct {
	p    *parser
	in   streamReader
	done bool
	root *Node // of a fragment

	// Scripts is that Write stops behind each script, which may write something
	// that goes before the rest.
	Scripts bool
	rest    string
}

// errMore is that the rest is still to come.
var errMore = errors.New("html: more is to come")

type streamReader struct {
	text string
	last bool
}

func (r *streamReader) Read(b []byte) (int, error) {
	if r.text == "" {
		if r.last {
			return 0, io.EOF
		}
		return 0, errMore
	}
	n := copy(b, r.text)
	r.text = r.text[n:]
	return n, nil
}

// NewStream returns the parser of a document.
func NewStream(scripting bool) *Stream {
	s := &Stream{}
	s.p = &parser{
		tokenizer:  NewTokenizer(&s.in),
		doc:        &Node{Type: DocumentNode},
		scripting:  scripting,
		framesetOK: true,
		im:         initialIM,
	}
	return s
}

// Doc is the document. It grows with Write.
func (s *Stream) Doc() *Node { return s.p.doc }

// Open reports whether the end tag of n is still to come.
func (s *Stream) Open(n *Node) bool {
	for _, o := range s.p.oe {
		if o == n {
			return !s.done
		}
	}
	return false
}

// Place is how far the parser has come: how many line ends are before that, and how many
// UTF-16 units in its line. The end of the document counts as one.
func (s *Stream) Place() (line, col int32) {
	line, col = s.p.tokenizer.place()
	if s.done {
		col++
	}
	return line, col
}

// Rest takes what Write has left because it stopped behind a script.
func (s *Stream) Rest() string {
	r := s.rest
	s.rest = ""
	return r
}

// Write parses the next part of the document; last is that it is the end.
func (s *Stream) Write(text string, last bool) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("%s", v)
			s.done = true
		}
		for n, b := range s.p.textNodes {
			n.Data = string(b)
		}
		s.p.textNodes = nil
	}()
	if s.done {
		return nil
	}
	p, z := s.p, s.p.tokenizer
	s.in.text, s.in.last, z.written = s.in.text+text, last, s.Scripts
	for {
		n := p.oe.top()
		in := n
		if n == s.root && n != nil {
			in = p.context
		}
		z.AllowCDATA(in != nil && in.Namespace != "")
		rawTag := z.rawTag
		tt := z.Next()
		if z.err == errMore {
			z.err, z.readErr = nil, nil
			keep := 0
			if raw := z.Raw(); tt == TextToken && rawTag == "" && !inTableTop(in) && !bytes.HasPrefix(raw, []byte("<!")) { // else CDATA
				keep = certain(raw)
			}
			if raw := z.Raw(); tt == TextToken && s.root != nil && rawTag != "" && rawTag != "script" && rawTag != "plaintext" {
				keep = certain(raw)
				if i := bytes.LastIndexByte(raw[:keep], '<'); i >= 0 && len(raw)-i <= len("</")+len(rawTag) { // may be the end tag
					keep = i
				}
			}
			z.raw.end = z.raw.start + keep
			z.data = z.raw
			z.rawTag = rawTag
			if keep == 0 {
				return nil
			}
		}
		p.tok = z.Token()
		if p.tok.Type == ErrorToken {
			if err = z.Err(); err != io.EOF {
				s.done = true
				return err
			}
			s.done = true
		}
		script := s.Scripts && p.tok.Type == EndTagToken && p.tok.DataAtom == a.Script
		p.parseCurrentToken()
		if s.done {
			return nil
		}
		if script {
			s.rest = string(z.buf[z.raw.end:]) + s.in.text
			z.buf, s.in.text = z.buf[:z.raw.end], ""
			z.err, z.readErr = nil, nil
			return nil
		}
	}
}

// certain is how much of a text means the same whatever follows it.
func certain(text []byte) int {
	n := len(text)
	if bytes.HasSuffix(text, []byte("</")) {
		n -= 2
	} else if bytes.HasSuffix(text, []byte("<")) || bytes.HasSuffix(text, []byte("\r")) {
		n--
	}
	const longest = 40 // than any name of a character
	if i := bytes.LastIndexByte(text[:n], '&'); i >= 0 && n-i < longest && bytes.IndexByte(text[i:n], ';') < 0 {
		n = i
	}
	return n
}

// inTableTop reports whether text in n goes somewhere else unless it is only
// spaces.
func inTableTop(n *Node) bool {
	if n == nil || n.Namespace != "" {
		return false
	}
	switch n.DataAtom {
	case a.Table, a.Tbody, a.Tfoot, a.Thead, a.Tr, a.Colgroup, a.Frameset:
		return true
	}
	return false
}

// NewFragmentStream returns the parser of markup that goes into context, an
// element that stands for the one it goes into: its parent, if it has one, is
// the form around that. Root has what is parsed.
func NewFragmentStream(context *Node, scripting, quirks bool) *Stream {
	s := &Stream{}
	z := NewTokenizer(&s.in)
	if context.Namespace == "" && (scripting || context.DataAtom != a.Noscript) {
		z = NewTokenizerFragment(&s.in, context.Data)
	}
	s.root = &Node{Type: ElementNode, DataAtom: a.Html, Data: a.Html.String()}
	s.p = &parser{tokenizer: z, doc: &Node{Type: DocumentNode}, scripting: scripting, quirks: quirks, fragment: true, context: context, oe: nodeStack{s.root}}
	s.p.doc.AppendChild(s.root)
	if context.DataAtom == a.Template && context.Namespace == "" {
		s.p.templateStack = append(s.p.templateStack, inTemplateIM)
	}
	s.p.resetInsertionMode()
	if context.Parent != nil {
		s.p.form = context.Parent
	} else if context.DataAtom == a.Form {
		s.p.form = context
	}
	return s
}

// Root is the element whose children a fragment is.
func (s *Stream) Root() *Node { return s.root }
