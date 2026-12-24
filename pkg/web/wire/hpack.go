package wire

import "golang.org/x/net/http2/hpack"

// encoder writes header blocks as Chromium's HpackEncoder does: what it knows
// by its number, :authority and the headers into the dynamic table, and the
// other pseudo headers never. Go's encoder has no way to say the last.
type encoder struct {
	table []field // the newest last
	size  int
	max   int
}

func newEncoder() *encoder { return &encoder{max: 4096} }

func (f field) size() int { return len(f.name) + len(f.value) + 32 }

func (e *encoder) resize(n int) {
	e.max = n
	e.evict()
}

func (e *encoder) evict() {
	i := 0
	for e.size > e.max {
		e.size -= e.table[i].size()
		i++
	}
	if i > 0 {
		e.table = append(e.table[:0:0], e.table[i:]...)
	}
}

// find has the numbers of the entry that is f, and of one with its name; 0:
// there is none.
func (e *encoder) find(f field) (whole, name int) {
	for i, s := range static[1:] {
		if s.name == f.name {
			if s.value == f.value {
				return i + 1, i + 1
			}
			if name == 0 {
				name = i + 1
			}
		}
	}
	for i := len(e.table) - 1; i >= 0; i-- {
		if t := e.table[i]; t.name == f.name {
			at := len(static) + len(e.table) - 1 - i
			if t.value == f.value {
				return at, at
			}
			if name == 0 {
				name = at
			}
		}
	}
	return 0, name
}

func (e *encoder) add(b []byte, f field) []byte {
	whole, name := e.find(f)
	if whole > 0 {
		return number(b, 0x80, 7, uint64(whole))
	}
	keep := f.name[0] != ':' || f.name == ":authority"
	if keep {
		b = number(b, 0x40, 6, uint64(name))
	} else {
		b = number(b, 0, 4, uint64(name))
	}
	if name == 0 {
		b = text(b, f.name)
	}
	b = text(b, f.value)
	if keep {
		if f.size() > e.max {
			e.table, e.size = nil, 0
			return b
		}
		e.table = append(e.table, f)
		e.size += f.size()
		e.evict()
	}
	return b
}

func number(b []byte, kind byte, bits uint, n uint64) []byte {
	most := uint64(1)<<bits - 1
	if n < most {
		return append(b, kind|byte(n))
	}
	b = append(b, kind|byte(most))
	for n -= most; n >= 128; n >>= 7 {
		b = append(b, byte(n)|0x80)
	}
	return append(b, byte(n))
}

func text(b []byte, s string) []byte {
	if n := hpack.HuffmanEncodeLength(s); n < uint64(len(s)) {
		return hpack.AppendHuffmanString(number(b, 0x80, 7, n), s)
	}
	return append(number(b, 0, 7, uint64(len(s))), s...)
}

// static is the table of RFC 7541, appendix A; it starts at 1.
var static = [...]field{{},
	{":authority", ""}, {":method", "GET"}, {":method", "POST"}, {":path", "/"}, {":path", "/index.html"},
	{":scheme", "http"}, {":scheme", "https"}, {":status", "200"}, {":status", "204"}, {":status", "206"},
	{":status", "304"}, {":status", "400"}, {":status", "404"}, {":status", "500"}, {"accept-charset", ""},
	{"accept-encoding", "gzip, deflate"}, {"accept-language", ""}, {"accept-ranges", ""}, {"accept", ""},
	{"access-control-allow-origin", ""}, {"age", ""}, {"allow", ""}, {"authorization", ""}, {"cache-control", ""},
	{"content-disposition", ""}, {"content-encoding", ""}, {"content-language", ""}, {"content-length", ""},
	{"content-location", ""}, {"content-range", ""}, {"content-type", ""}, {"cookie", ""}, {"date", ""},
	{"etag", ""}, {"expect", ""}, {"expires", ""}, {"from", ""}, {"host", ""}, {"if-match", ""},
	{"if-modified-since", ""}, {"if-none-match", ""}, {"if-range", ""}, {"if-unmodified-since", ""},
	{"last-modified", ""}, {"link", ""}, {"location", ""}, {"max-forwards", ""}, {"proxy-authenticate", ""},
	{"proxy-authorization", ""}, {"range", ""}, {"referer", ""}, {"refresh", ""}, {"retry-after", ""},
	{"server", ""}, {"set-cookie", ""}, {"strict-transport-security", ""}, {"transfer-encoding", ""},
	{"user-agent", ""}, {"vary", ""}, {"via", ""}, {"www-authenticate", ""},
}
