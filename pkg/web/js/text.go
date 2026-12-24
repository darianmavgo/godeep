package js

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"

	"godeep/pkg/web/v8/value"
)

// initTextHost registers what TextEncoder and TextDecoder (prelude/05_text.js)
// are made of:
//
//	__utf8len(s)               the length of s in UTF-8
//	__utf8(s, bytes)           writes s to bytes as far as it fits, whole
//	                           characters only: [UTF-16 units read, bytes written]
//	__decoder(label, fatal, ignoreBOM)
//	                           [name, decode] of an encoding, undefined if it is
//	                           unknown. decode(bytes, more) is a string, or
//	                           undefined if fatal and the bytes are not valid
func (r *Runtime) initTextHost() {
	set := func(name string, fn func(args []value.Value) value.Value) {
		r.v8iso.SetGlobal(name, value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			return fn(args), nil
		}))
	}
	str := func(args []value.Value, i int) string {
		if i < len(args) {
			return args[i].ToString()
		}
		return ""
	}
	on := func(args []value.Value, i int) bool { return i < len(args) && args[i].Truthy() }
	set("__utf8len", func(args []value.Value) value.Value {
		// A lone surrogate takes three bytes in the engine's strings, as the
		// U+FFFD it is encoded as does.
		return value.FromInt64(int64(len(str(args, 0))))
	})
	set("__utf8", func(args []value.Value) value.Value {
		if len(args) < 2 {
			return value.Undefined()
		}
		read, written := encodeUTF8(byteView(args[1]), str(args, 0))
		return value.FromArray(value.NewArray([]value.Value{value.FromInt64(int64(read)), value.FromInt64(int64(written))}, nil))
	})
	set("__decoder", func(args []value.Value) value.Value {
		d := newTextDecoder(str(args, 0), on(args, 1), on(args, 2))
		if d == nil {
			return value.Undefined()
		}
		decode := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			var in []byte
			if len(args) > 0 {
				in = byteView(args[0])
			}
			s, ok := d.decode(in, on(args, 1))
			if !ok {
				return value.Undefined(), nil
			}
			return value.FromString(s), nil
		})
		return value.FromArray(value.NewArray([]value.Value{value.FromString(d.name), decode}, nil))
	})
}

// byteView is the memory of a BufferSource, nil if v is none.
func byteView(v value.Value) []byte {
	if v.Obj() == nil {
		return nil
	}
	if b := v.Obj().ArrayBufferData(); b != nil {
		return b.Data
	}
	if t := v.Obj().TypedArrayData(); t != nil {
		if n, ok := t.Bounds(); ok {
			return t.Buffer.Data[t.ByteOffset:][:n*t.BytesPerElement]
		}
	}
	return nil
}

// encodeUTF8 writes the characters of s that fit in dst, U+FFFD for a lone
// surrogate, and returns the UTF-16 units read and the bytes written.
func encodeUTF8(dst []byte, s string) (read, written int) {
	n := len(s)
	if n > len(dst) {
		for n = len(dst); n > 0 && !utf8.RuneStart(s[n]); n-- {
		}
	}
	copy(dst, s[:n])
	for i := 0; i < n; {
		c := s[i]
		switch {
		case c < 0x80:
			i++
		case c < 0xe0:
			i += 2
		case c < 0xf0:
			if c == 0xed && s[i+1] >= 0xa0 {
				copy(dst[i:], "\uFFFD")
			}
			i += 3
		default:
			i += 4
			read++ // two units
		}
		read++
	}
	return read, n
}

// textDecoder is a TextDecoder (Encoding Standard 7.2).
type textDecoder struct {
	name             string
	fatal, ignoreBOM bool

	t       transform.Transformer
	rest    []byte // the start of a character whose end is yet to come
	started bool   // past where a byte order mark can be
}

func newTextDecoder(label string, fatal, ignoreBOM bool) *textDecoder {
	label = strings.Trim(label, "\t\n\f\r ")
	if strings.ContainsFunc(label, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil // htmlindex is more lenient
	}
	enc, err := htmlindex.Get(label)
	if err != nil {
		return nil
	}
	name, err := htmlindex.Name(enc)
	if err != nil || name == "replacement" {
		return nil
	}
	return &textDecoder{name: name, fatal: fatal, ignoreBOM: ignoreBOM, t: enc.NewDecoder()}
}

// decode decodes in, which may end within a character if there is more to
// come. It fails if the decoder is fatal and in is not valid.
func (d *textDecoder) decode(in []byte, more bool) (string, bool) {
	if len(d.rest) > 0 {
		in = append(d.rest, in...)
		d.rest = nil
	}
	if more && d.name == "utf-8" {
		cut := len(in) - partialRune(in)
		d.rest = bytes.Clone(in[cut:])
		in = in[:cut]
	}
	var out string
	if d.name == "utf-8" && utf8.Valid(in) {
		out = string(in)
	} else {
		var ok bool
		if out, ok = d.transform(in, !more || d.name == "utf-8"); !ok {
			d.reset()
			return "", false
		}
	}
	if !d.started && out != "" {
		d.started = true
		if !d.ignoreBOM && strings.HasPrefix(d.name, "utf-") {
			out = strings.TrimPrefix(out, "\uFEFF")
		}
	}
	if !more {
		d.reset()
	}
	return out, true
}

func (d *textDecoder) reset() {
	d.t.Reset()
	d.rest, d.started = nil, false
}

// transform decodes in, whose end is the end of a character if atEOF.
func (d *textDecoder) transform(in []byte, atEOF bool) (string, bool) {
	var out strings.Builder
	buf := make([]byte, 16<<10)
	for {
		n, used, err := d.t.Transform(buf, in, atEOF)
		if d.fatal && bytes.Contains(buf[:n], []byte("\uFFFD")) {
			return "", false
		}
		out.Write(buf[:n])
		in = in[used:]
		if errors.Is(err, transform.ErrShortDst) {
			continue
		}
		if errors.Is(err, transform.ErrShortSrc) {
			d.rest = bytes.Clone(in)
			err = nil
		}
		return out.String(), err == nil
	}
}

// partialRune is how many bytes at the end of b start a character that more
// bytes could complete.
func partialRune(b []byte) int {
	for n := 1; n <= 3 && n <= len(b); n++ {
		if tail := b[len(b)-n:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return n
			}
			break
		}
	}
	return 0
}
