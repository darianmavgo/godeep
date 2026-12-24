package content

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"iter"
)

// maxInflated is how much one chunk of a DecompressionStream may give.
const maxInflated = 256 << 20

// squeezer is the work of a CompressionStream or a DecompressionStream, which
// has its data in chunks and gives what it can after each.
type squeezer struct {
	out bytes.Buffer

	w io.WriteCloser // compresses

	// Decompressing reads its input by itself, so it is a coroutine that
	// stops where the input does.
	in    []byte
	last  bool // no more input comes
	step  func() (struct{}, bool)
	stop  func()
	ended bool // the compressed data has come to its end
	err   error
}

var errJunk = errors.New("Junk found after end of compressed data.")

func newSqueezer(compress bool, format string) (*squeezer, error) {
	s := &squeezer{stop: func() {}}
	if compress {
		switch format {
		case "gzip":
			s.w = gzip.NewWriter(&s.out)
		case "deflate":
			s.w = zlib.NewWriter(&s.out)
		case "deflate-raw":
			s.w, _ = flate.NewWriter(&s.out, flate.DefaultCompression)
		}
		if s.w == nil {
			return nil, fmt.Errorf("unknown compression format %q", format)
		}
		return s, nil
	}
	s.step, s.stop = iter.Pull(func(yield func(struct{}) bool) {
		s.err = s.inflate(format, squeezeInput{s, yield})
	})
	return s, nil
}

func (s *squeezer) inflate(format string, in squeezeInput) error {
	var r io.Reader
	var err error
	switch format {
	case "gzip":
		var z *gzip.Reader
		if z, err = gzip.NewReader(in); err == nil {
			z.Multistream(false)
			r = z
		}
	case "deflate":
		r, err = zlib.NewReader(in)
	case "deflate-raw":
		r = flate.NewReader(in)
	default:
		err = fmt.Errorf("unknown compression format %q", format)
	}
	if err == nil {
		_, err = io.Copy(limited{&s.out}, r)
	}
	switch {
	case err == nil:
		s.ended = true
		return nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("Compressed input was truncated.")
	}
	return fmt.Errorf("The compressed data was not valid: %v.", err)
}

// squeezeInput reads what the chunks bring, byte by byte where the format's
// reader wants that, so that nothing after the data's end is taken.
type squeezeInput struct {
	s     *squeezer
	yield func(struct{}) bool
}

func (r squeezeInput) wait() error {
	for len(r.s.in) == 0 {
		if r.s.last || !r.yield(struct{}{}) {
			return io.EOF
		}
	}
	return nil
}

func (r squeezeInput) Read(b []byte) (int, error) {
	if err := r.wait(); err != nil {
		return 0, err
	}
	n := copy(b, r.s.in)
	r.s.in = r.s.in[n:]
	return n, nil
}

func (r squeezeInput) ReadByte() (byte, error) {
	if err := r.wait(); err != nil {
		return 0, err
	}
	b := r.s.in[0]
	r.s.in = r.s.in[1:]
	return b, nil
}

type limited struct{ to *bytes.Buffer }

func (l limited) Write(b []byte) (int, error) {
	if l.to.Len()+len(b) > maxInflated {
		return 0, errors.New("the decompressed data is too large")
	}
	return l.to.Write(b)
}

// put takes a chunk, and with last the end of the data. What it gives is good
// even when there is an error too.
func (s *squeezer) put(chunk []byte, last bool) (out []byte, err error) {
	s.out.Reset()
	if s.w != nil {
		if _, err = s.w.Write(chunk); err == nil && last {
			err = s.w.Close()
		}
		return s.out.Bytes(), err
	}
	if s.ended {
		if len(chunk) > 0 {
			return nil, errJunk
		}
		return nil, nil
	}
	s.in, s.last = chunk, last
	s.step()
	if s.err != nil {
		return s.out.Bytes(), s.err
	}
	if s.ended && len(s.in) > 0 {
		return s.out.Bytes(), errJunk
	}
	return s.out.Bytes(), nil
}

// squeezeHost is what scripts ask for these streams: "open", whether to
// compress and the format give a number; "put" and "end" take that and the data
// in base64, and give what came of it, with what is wrong, if anything.
func (p *Page) squeezeHost(a []any) any {
	if len(a) < 3 {
		return nil
	}
	if fmt.Sprint(a[0]) == "open" {
		s, err := newSqueezer(fmt.Sprint(a[1]) == "compress", fmt.Sprint(a[2]))
		if err != nil {
			return nil
		}
		if p.squeezers == nil {
			p.squeezers = map[int]*squeezer{}
		}
		p.squeezed++
		p.squeezers[p.squeezed] = s
		return p.squeezed
	}
	id := toIntAny(a[1])
	s := p.squeezers[id]
	in, err := base64.StdEncoding.DecodeString(fmt.Sprint(a[2]))
	if s == nil || err != nil {
		return nil
	}
	last := fmt.Sprint(a[0]) == "end"
	out, err := s.put(in, last)
	wrong := ""
	if err != nil {
		wrong = err.Error()
	}
	if last || err != nil {
		s.stop()
		delete(p.squeezers, id)
	}
	return []any{base64.StdEncoding.EncodeToString(out), wrong}
}

func (p *Page) closeSqueezers() {
	for _, s := range p.squeezers {
		s.stop()
	}
	p.squeezers = nil
}
