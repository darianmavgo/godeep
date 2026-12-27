package wire

import (
	"bytes"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
)

// maxHead is how long a request's head may be to be put in order; a longer one
// goes out as it is.
const maxHead = 1 << 20

// HTTP1 is c for the requests of an http.Transport over HTTP/1, whose headers
// it puts in Chromium's order. Anything else that is written, TLS or what
// follows a CONNECT or an Upgrade, passes as it is. As with every connection
// of a Transport one goroutine writes at a time.
func HTTP1(c net.Conn, s Settings) net.Conn { return &conn1{Conn: c, order: s.order} }

// Got counts what has come for one request: over HTTP/1 heads and the marks of chunks
// too, over HTTP/2 the heads of frames and headers as they were packed.
type Got struct {
	n    atomic.Int64
	pack atomic.Int64 // of n, over HTTP/2: what came before the body
	body bool         // over HTTP/2: it has begun
	last bool         // over HTTP/2: nothing comes after this header block
	head []byte       // what there is of the answer's head
	text atomic.Pointer[string]
}

// Head is the head of the answer as it came, "" if it isn't there or is very long. One that
// only says that another follows doesn't count.
func (g *Got) Head() string {
	if s := g.text.Load(); s != nil {
		return *s
	}
	return ""
}

var headEnd = []byte("\r\n\r\n")

// take gets p, which came next. Only the goroutine that reads the connection calls it.
func (g *Got) take(p []byte) {
	for g.text.Load() == nil && len(p) > 0 {
		before := len(g.head)
		g.head = append(g.head, p[:min(len(p), maxHead)]...)
		from := max(0, before-3)
		at := bytes.Index(g.head[from:], headEnd)
		if at < 0 && len(g.head) <= maxHead {
			return // there is more to come
		}
		if at += from + len(headEnd); len(g.head) > maxHead && at > maxHead || at < from+len(headEnd) {
			g.text.Store(new(string))
			g.head = nil
			return
		}
		head := string(g.head[:at])
		p, g.head = p[at-before:], nil
		if _, status, _ := strings.Cut(head, " "); strings.HasPrefix(status, "1") && !strings.HasPrefix(status, "101") {
			continue
		}
		g.text.Store(&head)
	}
}

// Bytes is how many.
func (g *Got) Bytes() int64 { return g.n.Load() }

// Packed is how many of them were headers before the body, over HTTP/2.
func (g *Got) Packed() int64 { return g.pack.Load() }

// GotOver is the count for the request that c has last sent; nil if there is none,
// as over HTTP/2.
func GotOver(c net.Conn) *Got {
	if k, ok := c.(known); ok {
		c = k.Conn
	}
	if c, ok := c.(*conn1); ok {
		return c.got.Load()
	}
	return nil
}

func (c *conn1) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if g := c.got.Load(); g != nil {
		g.n.Add(int64(n))
		g.take(p[:n])
	}
	return n, err
}

type conn1 struct {
	net.Conn
	got   atomic.Pointer[Got]
	order orders
	raw   bool   // no more requests that are known
	head  []byte // what there is of a head that is not complete
	body  int64  // how much of the body is still to come
	chunk *chunks
}

func (c *conn1) Write(p []byte) (int, error) {
	if c.raw || c.body >= int64(len(p)) && len(p) > 0 {
		n, err := c.Conn.Write(p)
		if !c.raw {
			c.body -= int64(n)
		}
		return n, err
	}
	var out []byte
	for rest := p; len(rest) > 0; {
		switch {
		case c.raw:
			out, rest = append(out, rest...), nil
		case c.body > 0:
			n := min(c.body, int64(len(rest)))
			out, rest = append(out, rest[:n]...), rest[n:]
			c.body -= n
		case c.chunk != nil:
			n := c.chunk.take(rest)
			out, rest = append(out, rest[:n]...), rest[n:]
			if c.chunk.bad {
				c.raw = true
			}
			if c.chunk.done || c.raw {
				c.chunk = nil
			}
		default:
			before := len(c.head)
			c.head = append(c.head, rest...)
			if c.head[0] < 'A' || c.head[0] > 'Z' {
				c.raw = true
			} else if end := bytes.Index(c.head[max(0, before-3):], []byte("\r\n\r\n")); end >= 0 {
				end += max(0, before-3) + 4
				c.got.Store(new(Got))
				out = append(out, c.request(c.head[:end])...)
				rest, c.head = rest[end-before:], nil
				continue
			} else if len(c.head) <= maxHead {
				rest = nil
				continue
			} else {
				c.raw = true
			}
			out, rest, c.head = append(out, c.head...), nil, nil
		}
	}
	if len(out) == 0 {
		return len(p), nil
	}
	if _, err := c.Conn.Write(out); err != nil {
		return 0, err // the Transport gives the connection up
	}
	return len(p), nil
}

// request is head as Chromium writes it, and notes what comes after it.
func (c *conn1) request(head []byte) []byte {
	lines := strings.Split(string(head[:len(head)-4]), "\r\n")
	method, target, _ := strings.Cut(lines[0], " ")
	if method == "CONNECT" {
		c.raw = true
		return head
	}
	hs := make([]field, 0, len(lines))
	connection := false
	for _, l := range lines[1:] {
		name, value, ok := strings.Cut(l, ": ")
		if !ok {
			name, value, ok = strings.Cut(l, ":")
		}
		if !ok { // not a head that net/http writes
			c.raw = true
			return head
		}
		switch strings.ToLower(name) {
		case "connection":
			connection = true
		case "upgrade":
			c.raw = true
		case "content-length":
			c.body, _ = strconv.ParseInt(value, 10, 64)
		case "transfer-encoding":
			c.chunk = &chunks{}
		}
		hs = append(hs, field{Spelled(name), value})
	}
	if !connection {
		name := "Connection"
		if strings.HasPrefix(target, "http://") {
			name = "Proxy-Connection"
		}
		hs = append(hs, field{name, "keep-alive"})
	}
	hs = c.order.arrange(hs)
	out := make([]byte, 0, len(head)+32)
	out = append(append(out, lines[0]...), "\r\n"...)
	for _, h := range hs {
		out = append(append(append(append(out, h.name...), ": "...), h.value...), "\r\n"...)
	}
	return append(out, "\r\n"...)
}

// chunks finds the end of a chunked body.
type chunks struct {
	line      []byte
	left      int64 // of a chunk and the line end after it
	trailers  bool
	done, bad bool
}

func (c *chunks) take(p []byte) (n int) {
	for n < len(p) && !c.done && !c.bad {
		if c.left > 0 {
			k := min(c.left, int64(len(p)-n))
			c.left -= k
			n += int(k)
			continue
		}
		b := p[n]
		n++
		if b != '\n' {
			if c.line = append(c.line, b); len(c.line) > maxHead {
				c.bad = true
			}
			continue
		}
		line := strings.TrimSuffix(string(c.line), "\r")
		c.line = c.line[:0]
		if c.trailers {
			c.done = line == ""
			continue
		}
		size, _, _ := strings.Cut(line, ";")
		v, err := strconv.ParseInt(strings.TrimSpace(size), 16, 64)
		switch {
		case err != nil || v < 0 || v > 1<<62:
			c.bad = true
		case v == 0:
			c.trailers = true
		default:
			c.left = v + 2
		}
	}
	return n
}
