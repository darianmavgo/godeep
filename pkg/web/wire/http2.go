package wire

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"

	"godeep/pkg/web/mode"
	"godeep/pkg/web/tls"
)

// Settings are what a connection says of itself when it starts.
type Settings struct {
	list      []http2.Setting // in the order they are sent
	Window    uint32          // of the connection, past the first 65535 bytes
	order     orders
	pseudo    map[string]int // the order of :method and the others
	hello     *tls.Hello     // of TLS, nil for that of Go
	quicHello *tls.Hello     // the same over QUIC
	early     bool           // and requests may go with it
	// Sessions, if not nil, has what servers gave for the next connection.
	Sessions *tls.Sessions
}

var settingIDs = map[string]http2.SettingID{
	"HEADER_TABLE_SIZE": http2.SettingHeaderTableSize, "ENABLE_PUSH": http2.SettingEnablePush,
	"INITIAL_WINDOW_SIZE": http2.SettingInitialWindowSize, "MAX_HEADER_LIST_SIZE": http2.SettingMaxHeaderListSize,
}

// Of are the settings of the browser's mode.
func Of(m *mode.Mode) (Settings, error) {
	s, err := ParseSettings(m.Get("http2.settings"), uint32(m.Int("http2.connection_window")))
	if err != nil {
		return s, err
	}
	s.pseudo = places(m.Get("http2.pseudo_headers"))
	for _, n := range []string{":method", ":authority", ":scheme", ":path"} {
		if _, ok := s.pseudo[n]; !ok {
			return Settings{}, fmt.Errorf("wire: http2.pseudo_headers has no %s", n)
		}
	}
	s.pseudo[":protocol"] = len(s.pseudo)
	s.order = orders{}
	for kind, names := range m.Under("request.header_order.") {
		s.order[kind] = places(names)
	}
	if s.hello, err = helloOf(m); err != nil {
		return Settings{}, err
	}
	if s.quicHello, err = quicHelloOf(m, s.hello); err != nil {
		return Settings{}, err
	}
	s.early = m.Bool("http3.early_data")
	if s.hello != nil && m.Bool("tls.resumption") {
		s.Sessions = new(tls.Sessions)
	}
	return s, nil
}

// ParseSettings reads "HEADER_TABLE_SIZE=65536 ENABLE_PUSH=0 …".
func ParseSettings(s string, window uint32) (Settings, error) {
	out := Settings{Window: window}
	for _, f := range strings.Fields(s) {
		name, value, _ := strings.Cut(f, "=")
		id, ok := settingIDs[name]
		v, err := strconv.ParseUint(value, 10, 31)
		if !ok || err != nil {
			return Settings{}, fmt.Errorf("wire: the HTTP/2 setting %q", f)
		}
		out.list = append(out.list, http2.Setting{ID: id, Val: uint32(v)})
	}
	if out.get(http2.SettingInitialWindowSize) == 0 || out.get(http2.SettingMaxHeaderListSize) == 0 || window == 0 {
		return Settings{}, fmt.Errorf("wire: the HTTP/2 settings %q have no window or no limit for headers", s)
	}
	return out, nil
}

func (s Settings) get(id http2.SettingID) uint32 {
	for _, x := range s.list {
		if x.ID == id {
			return x.Val
		}
	}
	return 0
}

// Configure has t keep to s: what is told a server has to be what is done.
func (s Settings) Configure(t *http.Transport) {
	t.MaxResponseHeaderBytes = int64(s.get(http2.SettingMaxHeaderListSize))
	t.HTTP2 = &http.HTTP2Config{
		MaxDecoderHeaderTableSize:     int(cmp.Or(s.get(http2.SettingHeaderTableSize), 4096)),
		MaxEncoderHeaderTableSize:     maxTable,
		MaxReadFrameSize:              frameSize, // it isn't announced, so this is the limit
		MaxReceiveBufferPerStream:     int(s.get(http2.SettingInitialWindowSize)),
		MaxReceiveBufferPerConnection: int(s.Window),
	}
}

const (
	frameSize = 16384
	maxTable  = 65536
	headLen   = 9
	// maxBlock is how long a request's headers may be; the Transport lets
	// through no more than the server allows.
	maxBlock = 16 << 20
)

// HTTP2 is c for the requests of an http.Transport over HTTP/2 that was given
// s by Configure. The first settings, and each request's headers, go out as
// Chromium writes them; every other frame passes as it is.
func HTTP2(c net.Conn, s Settings) net.Conn {
	t := &conn2{Conn: c, settings: s, enc: newEncoder(), skip: len(http2.ClientPreface)}
	t.dec = hpack.NewDecoder(4096, func(f hpack.HeaderField) { t.fields = append(t.fields, field{f.Name, f.Value}) })
	t.dec.SetAllowedMaxDynamicTableSize(maxTable)
	return t
}

type conn2 struct {
	net.Conn
	settings Settings

	// Of the one goroutine that writes at a time.
	told   bool   // the first settings have gone
	head   []byte // of a frame whose head or payload is not complete
	skip   int    // how much passes as it is
	block  []byte // of a header block that is not complete
	flags  byte
	fields []field
	dec    *hpack.Decoder
	enc    *encoder

	// Of the one that reads.
	in     [headLen]byte
	inHave int
	inSkip int

	mu   sync.Mutex
	open [8][]uint32 // streams by priority, for what a new one depends on
	next *Got        // for the next stream, see Expect
	got  map[uint32]*Got
}

// Expect has what comes for the next request over c counted, if c is an HTTP/2
// connection; else it is nil. It is to be called while net/http puts the headers of that
// request together (httptrace's WroteHeaderField): no other can come between then.
func Expect(c net.Conn) *Got {
	if k, ok := c.(known); ok {
		c = k.Conn
	}
	h, ok := c.(*conn2)
	if !ok {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next = new(Got)
	return h.next
}

// counts adds a frame of the server's, as SpdySession does: of a header block in several
// frames only the last counts.
func (c *conn2) counts(kind http2.FrameType, flags http2.Flags, id uint32, size int) {
	if kind != http2.FrameData && kind != http2.FrameHeaders && kind != http2.FrameContinuation && kind != http2.FrameRSTStream {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	g := c.got[id]
	if g == nil {
		return
	}
	switch over := flags.Has(http2.FlagDataEndStream); kind {
	case http2.FrameRSTStream:
		delete(c.got, id)
	case http2.FrameData:
		g.body = true
		g.n.Add(int64(headLen + size))
		if over {
			delete(c.got, id)
		}
	case http2.FrameHeaders, http2.FrameContinuation:
		if kind == http2.FrameHeaders {
			g.last = over
		}
		if !flags.Has(http2.FlagHeadersEndHeaders) {
			return
		}
		g.n.Add(int64(headLen + size))
		if !g.body {
			g.pack.Add(int64(headLen + size))
		}
		if g.last {
			delete(c.got, id)
		}
	}
}

func (c *conn2) Write(p []byte) (int, error) {
	if len(c.head) == 0 && c.skip >= len(p) {
		n, err := c.Conn.Write(p)
		c.skip -= n
		return n, err
	}
	out := make([]byte, 0, len(p)+256)
	for rest := p; len(rest) > 0; {
		if c.skip > 0 {
			n := min(c.skip, len(rest))
			out, rest = append(out, rest[:n]...), rest[n:]
			c.skip -= n
			continue
		}
		if n := min(headLen-len(c.head), len(rest)); n > 0 {
			c.head, rest = append(c.head, rest[:n]...), rest[n:]
			if len(c.head) < headLen {
				break
			}
		}
		size := int(c.head[0])<<16 | int(c.head[1])<<8 | int(c.head[2])
		kind, flags := http2.FrameType(c.head[3]), http2.Flags(c.head[4])
		id := binary.BigEndian.Uint32(c.head[5:]) & (1<<31 - 1)
		mine := kind == http2.FrameHeaders || kind == http2.FrameContinuation ||
			kind == http2.FrameSettings && !flags.Has(http2.FlagSettingsAck)
		if !mine {
			if kind == http2.FrameRSTStream {
				c.closed(id)
			}
			out, c.head, c.skip = append(out, c.head...), c.head[:0], size
			continue
		}
		n := min(headLen+size-len(c.head), len(rest))
		c.head, rest = append(c.head, rest[:n]...), rest[n:]
		if len(c.head) < headLen+size {
			break
		}
		var err error
		if out, err = c.frame(out, kind, flags, id, c.head[headLen:]); err != nil {
			return 0, err
		}
		c.head = c.head[:0]
	}
	if len(out) > 0 {
		if _, err := c.Conn.Write(out); err != nil {
			return 0, err // the Transport gives the connection up
		}
	}
	return len(p), nil
}

// frame adds to out what the frame is for Chromium.
func (c *conn2) frame(out []byte, kind http2.FrameType, flags http2.Flags, id uint32, body []byte) ([]byte, error) {
	if kind == http2.FrameSettings {
		if c.told {
			return append(out, c.head...), nil
		}
		c.told = true
		out = frameHead(out, 6*len(c.settings.list), http2.FrameSettings, 0, 0)
		for _, s := range c.settings.list {
			out = binary.BigEndian.AppendUint16(out, uint16(s.ID))
			out = binary.BigEndian.AppendUint32(out, s.Val)
		}
		return out, nil
	}
	if kind == http2.FrameHeaders {
		pad := 0
		if flags.Has(http2.FlagHeadersPadded) {
			if len(body) < 1 {
				return nil, errFrame
			}
			pad, body = int(body[0]), body[1:]
		}
		if flags.Has(http2.FlagHeadersPriority) {
			if len(body) < 5 {
				return nil, errFrame
			}
			body = body[5:]
		}
		if pad > len(body) {
			return nil, errFrame
		}
		c.block, c.flags = append(c.block[:0], body[:len(body)-pad]...), byte(flags&http2.FlagHeadersEndStream)
	} else {
		c.block = append(c.block, body...)
	}
	if len(c.block) > maxBlock {
		return nil, errFrame
	}
	if !flags.Has(http2.FlagHeadersEndHeaders) { // the same bit for a CONTINUATION
		return out, nil
	}
	return c.headers(out, id)
}

var errFrame = fmt.Errorf("wire: headers that net/http doesn't write")

func frameHead(b []byte, size int, kind http2.FrameType, flags http2.Flags, id uint32) []byte {
	b = append(b, byte(size>>16), byte(size>>8), byte(size), byte(kind), byte(flags))
	return binary.BigEndian.AppendUint32(b, id)
}

// headers writes the header block again, in Chromium's order.
func (c *conn2) headers(out []byte, id uint32) ([]byte, error) {
	c.mu.Lock()
	if c.next != nil {
		if c.got == nil {
			c.got = map[uint32]*Got{}
		}
		c.got[id], c.next = c.next, nil
	}
	c.mu.Unlock()
	sizes, block, err := c.sizes(c.block)
	if err != nil {
		return nil, err
	}
	c.fields = c.fields[:0]
	if _, err := c.dec.Write(c.block); err != nil {
		return nil, err
	}
	if err := c.dec.Close(); err != nil {
		return nil, err
	}
	block = append(make([]byte, 0, len(c.block)+64), sizes...)
	fs := c.fields
	request := len(fs) > 0 && strings.HasPrefix(fs[0].name, ":") // else trailers
	urgency := 3
	if request {
		n := 0
		for n < len(fs) && strings.HasPrefix(fs[n].name, ":") {
			n++
		}
		slices.SortStableFunc(fs[:n], func(a, b field) int { return c.settings.pseudo[a.name] - c.settings.pseudo[b.name] })
		fs = fs[:n+len(c.settings.order.arrange(fs[n:]))]
		for _, f := range fs[n:] {
			if f.name == "priority" {
				urgency = urgencyOf(f.value)
			}
		}
	}
	for _, f := range fs {
		block = c.enc.add(block, f)
	}
	flags := http2.Flags(c.flags)
	var prio []byte
	if request {
		flags |= http2.FlagHeadersPriority
		prio = binary.BigEndian.AppendUint32(nil, c.opened(id, urgency)|1<<31) // exclusive
		prio = append(prio, byte(weight(urgency)-1))
	}
	n := min(len(block), frameSize-len(prio))
	if n == len(block) {
		flags |= http2.FlagHeadersEndHeaders
	}
	out = append(append(frameHead(out, len(prio)+n, http2.FrameHeaders, flags, id), prio...), block[:n]...)
	for block = block[n:]; len(block) > 0; block = block[n:] {
		if n, flags = min(len(block), frameSize), 0; n == len(block) {
			flags = http2.FlagContinuationEndHeaders
		}
		out = append(frameHead(out, n, http2.FrameContinuation, flags, id), block[:n]...)
	}
	return out, nil
}

// sizes splits off the changes of the table's size that a block starts with,
// and makes them.
func (c *conn2) sizes(b []byte) (sizes, rest []byte, err error) {
	rest = b
	for len(rest) > 0 && rest[0]&0xe0 == 0x20 {
		n, i := uint64(rest[0]&0x1f), 1
		if n == 0x1f {
			for shift := 0; ; shift += 7 {
				if i >= len(rest) || shift > 28 {
					return nil, nil, errFrame
				}
				x := rest[i]
				i++
				n += uint64(x&0x7f) << shift
				if x < 0x80 {
					break
				}
			}
		}
		if n > maxTable {
			return nil, nil, errFrame
		}
		c.enc.resize(int(n))
		rest = rest[i:]
	}
	return b[:len(b)-len(rest)], rest, nil
}

// urgencyOf is the u of a Priority header, 3 if it has none. Chromium's five
// priorities have the same numbers in both places.
func urgencyOf(v string) int {
	for _, p := range strings.Split(v, ",") {
		if n, ok := strings.CutPrefix(strings.TrimSpace(p), "u="); ok && len(n) == 1 && n[0] >= '0' && n[0] <= '7' {
			return int(n[0] - '0')
		}
	}
	return 3
}

// weight is Spdy3PriorityToHttp2Weight.
func weight(priority int) int { return int(float32(255.9)/7*float32(7-priority)) + 1 }

// opened notes a new stream and has the one it depends on: the last of those
// as urgent or more (Http2PriorityDependencies::OnStreamCreation).
func (c *conn2) opened(id uint32, urgency int) (parent uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := urgency; i >= 0 && parent == 0; i-- {
		if s := c.open[i]; len(s) > 0 {
			parent = s[len(s)-1]
		}
	}
	c.open[urgency] = append(c.open[urgency], id)
	return parent
}

func (c *conn2) closed(id uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, s := range c.open {
		if at := slices.Index(s, id); at >= 0 {
			c.open[i] = slices.Delete(s, at, at+1)
			return
		}
	}
}

// Read looks for the ends of streams in what the server sends.
func (c *conn2) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	for b := p[:n]; len(b) > 0; {
		if c.inSkip > 0 {
			k := min(c.inSkip, len(b))
			c.inSkip -= k
			b = b[k:]
			continue
		}
		k := copy(c.in[c.inHave:], b)
		c.inHave += k
		b = b[k:]
		if c.inHave < headLen {
			break
		}
		c.inHave = 0
		c.inSkip = int(c.in[0])<<16 | int(c.in[1])<<8 | int(c.in[2])
		kind := http2.FrameType(c.in[3])
		c.counts(kind, http2.Flags(c.in[4]), binary.BigEndian.Uint32(c.in[5:])&(1<<31-1), c.inSkip)
		if kind == http2.FrameRSTStream || (kind == http2.FrameData || kind == http2.FrameHeaders) && c.in[4]&byte(http2.FlagDataEndStream) != 0 {
			c.closed(binary.BigEndian.Uint32(c.in[5:]) & (1<<31 - 1))
		}
	}
	return n, err
}
