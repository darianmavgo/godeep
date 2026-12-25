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
	s.in.text, s.in.last = s.in.text+text, last
	for {
		n := p.oe.top()
		z.AllowCDATA(n != nil && n.Namespace != "")
		rawTag := z.rawTag
		tt := z.Next()
		if z.err == errMore {
			z.err, z.readErr = nil, nil
			keep := 0
			if raw := z.Raw(); tt == TextToken && rawTag == "" && !inTableTop(n) && !bytes.HasPrefix(raw, []byte("<!")) { // else CDATA
				keep = certain(raw)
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
