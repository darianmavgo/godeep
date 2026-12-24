package wiretap

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

// Header is one header as it was sent: its place and its letters count.
type Header struct{ Name, Value string }

// Exchange is a request and its answer.
type Exchange struct {
	Conn    int // of Traffic.Conns
	At      time.Time
	Proto   string // h2 or http/1.1
	Method  string
	URL     string
	Headers []Header // with HTTP/2's pseudo headers
	Body    []byte   `json:"-"`

	Status      int // 0: no answer
	Answer      []Header
	AnswerBody  []byte `json:"-"` // as sent, so maybe compressed
	AnswerBytes int
}

// Get is the first header of h with that name.
func Get(h []Header, name string) string {
	for _, v := range h {
		if strings.EqualFold(v.Name, name) {
			return v.Value
		}
	}
	return ""
}

// Text is the answer's body without its compression.
func (e *Exchange) Text() ([]byte, error) {
	var r io.Reader = bytes.NewReader(e.AnswerBody)
	var err error
	if len(e.AnswerBody) == 0 {
		return nil, nil
	}
	switch enc := strings.ToLower(Get(e.Answer, "content-encoding")); enc {
	case "", "identity":
	case "gzip":
		r, err = gzip.NewReader(r)
	case "deflate":
		r, err = zlib.NewReader(r)
	case "br":
		r = brotli.NewReader(r)
	case "zstd":
		var z *zstd.Decoder
		if z, err = zstd.NewReader(r); err == nil {
			defer z.Close()
			r = z
		}
	default:
		err = fmt.Errorf("content-encoding %s can't be read", enc)
	}
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// Link is what is known of a connection.
type Link struct {
	Addr, Version, Cipher, Proto string
	Opened                       time.Time
	Hello                        []byte   `json:"-"`
	Start                        []string // HTTP/2's frames up to the first request
	Bytes                        [2]int   // sent and received, TLS included
	Error                        string   `json:",omitempty"` // why it can't be read, or not to its end
}

// Traffic is all that a browser did.
type Traffic struct {
	Conns     []Link
	Exchanges []*Exchange // by time
}

// Read reads all recorded connections.
func Read(conns []*Conn, keys Keys) *Traffic {
	t := &Traffic{}
	for i, c := range conns {
		l := Link{Addr: c.Addr, Opened: c.Opened, Bytes: [2]int{len(c.Out.Data), len(c.In.Data)}}
		out, in, scheme := &c.Out, &c.In, "http"
		var err error
		if c.Out.Data[0] == 22 {
			var s *Session
			s, err = Open(c, keys)
			l.Version, l.Cipher, l.Hello = s.Version, s.Cipher, s.Hello
			out, in, scheme = &s.Out, &s.In, "https"
		}
		var ex []*Exchange
		var herr error
		if bytes.HasPrefix(out.Data, []byte(http2.ClientPreface)) {
			l.Proto = "h2"
			ex, l.Start, herr = readHTTP2(out, in)
		} else if len(out.Data) > 0 {
			l.Proto = "http/1.1"
			ex, herr = readHTTP1(out, in, scheme)
		}
		if err = errors.Join(err, herr); err != nil {
			l.Error = err.Error()
		}
		for _, e := range ex {
			e.Conn, e.Proto, e.AnswerBytes = i, l.Proto, len(e.AnswerBody)
		}
		t.Conns = append(t.Conns, l)
		t.Exchanges = append(t.Exchanges, ex...)
	}
	slices.SortStableFunc(t.Exchanges, func(a, b *Exchange) int { return cmp.Compare(a.At.UnixNano(), b.At.UnixNano()) })
	return t
}

// message takes one HTTP/1 message off b. bodyless says that no body follows
// whatever the headers say.
func message(b []byte, request bool, bodyless func(status int) bool) (first string, h []Header, body, rest []byte, err error) {
	i := bytes.Index(b, []byte("\r\n\r\n"))
	if i < 0 {
		return "", nil, nil, nil, io.ErrUnexpectedEOF
	}
	lines := strings.Split(string(b[:i]), "\r\n")
	rest = b[i+4:]
	for _, l := range lines[1:] {
		k, v, _ := strings.Cut(l, ":")
		h = append(h, Header{k, strings.TrimSpace(v)})
	}
	first = lines[0]
	if !request && bodyless(statusOf(first)) {
		return first, h, nil, rest, nil
	}
	if strings.EqualFold(Get(h, "transfer-encoding"), "chunked") {
		for {
			i := bytes.Index(rest, []byte("\r\n"))
			if i < 0 {
				return first, h, body, nil, io.ErrUnexpectedEOF
			}
			size, _, _ := strings.Cut(string(rest[:i]), ";")
			n, err := strconv.ParseUint(strings.TrimSpace(size), 16, 31)
			if err != nil {
				return first, h, body, nil, err
			}
			rest = rest[i+2:]
			if len(rest) < int(n)+2 {
				return first, h, append(body, rest...), nil, io.ErrUnexpectedEOF
			}
			if n == 0 { // trailers aren't expected
				return first, h, body, rest[2:], nil
			}
			body, rest = append(body, rest[:n]...), rest[n+2:]
		}
	}
	size := Get(h, "content-length")
	if size == "" {
		if request {
			return first, h, nil, rest, nil
		}
		return first, h, rest, nil, nil // to the end of the connection
	}
	n, err := strconv.Atoi(size)
	if err != nil || n < 0 {
		return first, h, nil, nil, fmt.Errorf("content-length %q", size)
	}
	if n > len(rest) {
		return first, h, rest, nil, io.ErrUnexpectedEOF
	}
	return first, h, rest[:n], rest[n:], nil
}

func statusOf(line string) int {
	if f := strings.Fields(line); len(f) > 1 {
		n, _ := strconv.Atoi(f[1])
		return n
	}
	return 0
}

func readHTTP1(out, in *Stream, scheme string) (ex []*Exchange, err error) {
	for b := out.Data; len(b) > 0; {
		at := out.At(len(out.Data) - len(b))
		first, h, body, rest, err := message(b, true, nil)
		if err != nil {
			return ex, fmt.Errorf("request %d: %w", len(ex)+1, err)
		}
		f := strings.Fields(first)
		if len(f) != 3 {
			return ex, fmt.Errorf("request %d begins with %q", len(ex)+1, first)
		}
		ex = append(ex, &Exchange{At: at, Method: f[0], URL: scheme + "://" + Get(h, "host") + f[1], Headers: h, Body: body})
		b = rest
	}
	b := in.Data
	for i, e := range ex {
		for e.Status < 200 {
			if len(b) == 0 {
				return ex, nil
			}
			first, h, body, rest, err := message(b, false, func(s int) bool { return e.Method == "HEAD" || s < 200 || s == 204 || s == 304 })
			e.Status, e.Answer, e.AnswerBody, b = statusOf(first), h, body, rest
			if err != nil {
				return ex, fmt.Errorf("answer %d: %w", i+1, err)
			}
			if e.Status == 101 || e.Status == 0 {
				return ex, nil
			}
		}
	}
	return ex, nil
}

func readHTTP2(out, in *Stream) (ex []*Exchange, start []string, err error) {
	streams := map[uint32]*Exchange{}
	framer := func(b []byte) (*http2.Framer, *bytes.Reader) {
		r := bytes.NewReader(b)
		f := http2.NewFramer(io.Discard, r)
		f.SetMaxReadFrameSize(1<<24 - 1)
		f.ReadMetaHeaders = hpack.NewDecoder(4096, nil)
		f.ReadMetaHeaders.SetAllowedMaxDynamicTableSize(1 << 20) // what the other side allowed
		return f, r
	}
	data := out.Data[len(http2.ClientPreface):]
	f, r := framer(data)
	for {
		at := out.At(len(out.Data) - r.Len())
		v, err := f.ReadFrame()
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return ex, start, fmt.Errorf("sent: %w", err)
		}
		switch v := v.(type) {
		case *http2.SettingsFrame:
			if !v.IsAck() && len(ex) == 0 {
				t := "SETTINGS"
				_ = v.ForeachSetting(func(s http2.Setting) error { t += fmt.Sprintf(" %v=%d", s.ID, s.Val); return nil })
				start = append(start, t)
			}
		case *http2.WindowUpdateFrame:
			if len(ex) == 0 {
				start = append(start, fmt.Sprintf("WINDOW_UPDATE %d", v.Increment))
			}
		case *http2.MetaHeadersFrame:
			if e := streams[v.StreamID]; e != nil {
				continue // trailers
			}
			e := &Exchange{At: at}
			for _, h := range v.Fields {
				e.Headers = append(e.Headers, Header{h.Name, h.Value})
			}
			e.Method = Get(e.Headers, ":method")
			e.URL = Get(e.Headers, ":scheme") + "://" + Get(e.Headers, ":authority") + Get(e.Headers, ":path")
			if len(ex) == 0 {
				t := fmt.Sprintf("HEADERS stream=%d", v.StreamID)
				if v.HasPriority() {
					t += fmt.Sprintf(" weight=%d exclusive=%v", int(v.Priority.Weight)+1, v.Priority.Exclusive)
				}
				start = append(start, t)
			}
			streams[v.StreamID] = e
			ex = append(ex, e)
		case *http2.DataFrame:
			if e := streams[v.StreamID]; e != nil {
				e.Body = append(e.Body, v.Data()...)
			}
		}
	}
	f, _ = framer(in.Data)
	for {
		v, err := f.ReadFrame()
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return ex, start, nil
		}
		if err != nil {
			return ex, start, fmt.Errorf("received: %w", err)
		}
		e := streams[v.Header().StreamID]
		if e == nil {
			continue
		}
		switch v := v.(type) {
		case *http2.MetaHeadersFrame:
			if e.Status >= 200 {
				continue // trailers
			}
			e.Answer = nil
			for _, h := range v.Fields {
				e.Answer = append(e.Answer, Header{h.Name, h.Value})
			}
			e.Status, _ = strconv.Atoi(Get(e.Answer, ":status"))
		case *http2.DataFrame:
			e.AnswerBody = append(e.AnswerBody, v.Data()...)
		}
	}
}
