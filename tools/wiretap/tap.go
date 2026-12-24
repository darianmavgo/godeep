// Package wiretap records what a browser on this computer sends and gets, byte
// for byte, and reads it with the keys that the browser itself writes down
// (NSS's key log). Nothing in between speaks TLS or HTTP: the site sees the
// browser's own handshake and frames.
package wiretap

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/cryptobyte"
)

// Stream is one direction of a connection.
type Stream struct {
	Data  []byte
	marks []mark
}

type mark struct {
	end int
	at  time.Time
}

// At is when the byte at offset came.
func (s *Stream) At(offset int) time.Time {
	for _, m := range s.marks {
		if offset < m.end {
			return m.at
		}
	}
	if len(s.marks) > 0 {
		return s.marks[len(s.marks)-1].at
	}
	return time.Time{}
}

func (s *Stream) add(b []byte, at time.Time) {
	if len(b) > 0 {
		s.Data = append(s.Data, b...)
		s.marks = append(s.marks, mark{len(s.Data), at})
	}
}

// Conn is a recorded connection.
type Conn struct {
	Addr    string // as the browser named it
	Opened  time.Time
	Out, In Stream
}

// Tap records connections.
type Tap struct {
	// Route has other addresses for some hosts: HOST to HOST:PORT.
	Route map[string]string

	mu    sync.Mutex
	conns []*Conn
	last  time.Time
}

// Last is when bytes last went either way.
func (t *Tap) Last() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last
}

// Conns are copies of the connections so far that carried something.
func (t *Tap) Conns() (out []*Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.conns {
		if len(c.Out.Data) == 0 {
			continue
		}
		d := *c
		d.Out.Data, d.In.Data = bytes.Clone(c.Out.Data), bytes.Clone(c.In.Data)
		d.Out.marks, d.In.marks = append([]mark(nil), c.Out.marks...), append([]mark(nil), c.In.marks...)
		out = append(out, &d)
	}
	return out
}

func (t *Tap) opened(addr string) *Conn {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := &Conn{Addr: addr, Opened: time.Now()}
	t.conns = append(t.conns, c)
	return c
}

func (t *Tap) went(s *Stream, b []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = time.Now()
	s.add(b, t.last)
}

func (t *Tap) reach(ctx context.Context, network, addr string) (net.Conn, error) {
	if host, _, err := net.SplitHostPort(addr); err == nil && t.Route[host] != "" {
		addr = t.Route[host]
	}
	return (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, network, addr)
}

// Dial opens a recorded connection, for a browser that takes a dialer.
func (t *Tap) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := t.reach(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return &tapped{c, t, t.opened(addr)}, nil
}

type tapped struct {
	net.Conn
	t *Tap
	c *Conn
}

func (c *tapped) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.t.went(&c.c.In, b[:n])
	return n, err
}

func (c *tapped) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.t.went(&c.c.Out, b[:n])
	return n, err
}

// Listen takes the connections of a browser that was told to find every host
// at the address it returns, and passes them on to the host that the first
// bytes name.
func (t *Tap) Listen() (addr string, stop func(), err error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go t.pass(ctx, c)
		}
	}()
	return l.Addr().String(), func() { cancel(); l.Close() }, nil
}

func (t *Tap) pass(ctx context.Context, from net.Conn) {
	defer from.Close()
	defer context.AfterFunc(ctx, func() { from.Close() })()
	first, to, err := destination(from)
	if err != nil {
		return // opened in advance and never used
	}
	c, err := t.Dial(ctx, "tcp", to)
	if err != nil {
		return
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if _, err := c.Write(first); err != nil {
		return
	}
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		_, _ = io.Copy(from, c)
		if h, ok := from.(*net.TCPConn); ok {
			_ = h.CloseWrite()
		}
	}()
	_, _ = io.Copy(c, from)
	if h, ok := c.(*tapped).Conn.(*net.TCPConn); ok {
		_ = h.CloseWrite()
	}
	<-answered
}

// destination reads until it is clear which host c is for.
func destination(c io.Reader) (read []byte, addr string, err error) {
	b := make([]byte, 16<<10)
	for {
		n, err := c.Read(b)
		read = append(read, b[:n]...)
		if len(read) > 0 && read[0] == 22 {
			if hs := FirstHandshake(read); hs != nil {
				name := serverName(hs)
				if name == "" {
					return read, "", errors.New("a ClientHello without a name")
				}
				return read, net.JoinHostPort(name, "443"), nil
			}
		} else if i := bytes.Index(read, []byte("\r\n\r\n")); i >= 0 {
			s := bufio.NewScanner(bytes.NewReader(read[:i]))
			for s.Scan() {
				if k, v, _ := strings.Cut(s.Text(), ":"); strings.EqualFold(k, "host") {
					v = strings.TrimSpace(v)
					if !strings.Contains(v, ":") {
						v += ":80"
					}
					return read, v, nil
				}
			}
			return read, "", errors.New("a request without a host")
		}
		if err != nil {
			return read, "", err
		}
	}
}

// FirstHandshake is the first handshake message in a TLS stream, or nil if it
// isn't whole. A ClientHello can be in several records.
func FirstHandshake(b []byte) (hs []byte) {
	for len(b) >= 5 && b[0] == 22 {
		n := int(b[3])<<8 | int(b[4])
		if len(b) < 5+n {
			return nil
		}
		hs, b = append(hs, b[5:5+n]...), b[5+n:]
		if len(hs) >= 4 {
			if size := 4 + int(hs[1])<<16 + int(hs[2])<<8 + int(hs[3]); len(hs) >= size {
				return hs[:size]
			}
		}
	}
	return nil
}

func serverName(hello []byte) string {
	exts, ok := helloExtensions(hello, true)
	if !ok {
		return ""
	}
	s := cryptobyte.String(exts[0])
	var list, name cryptobyte.String
	var typ uint8
	if !s.ReadUint16LengthPrefixed(&list) || !list.ReadUint8(&typ) || !list.ReadUint16LengthPrefixed(&name) {
		return ""
	}
	return string(name)
}

// helloExtensions are those of a ClientHello or a ServerHello.
func helloExtensions(hs []byte, client bool) (map[uint16][]byte, bool) {
	s := cryptobyte.String(hs)
	var skip, exts cryptobyte.String
	if !s.Skip(4+2+32) || !s.ReadUint8LengthPrefixed(&skip) {
		return nil, false
	}
	if client {
		if !s.ReadUint16LengthPrefixed(&skip) || !s.ReadUint8LengthPrefixed(&skip) {
			return nil, false
		}
	} else if !s.Skip(3) {
		return nil, false
	}
	out := map[uint16][]byte{}
	if s.Empty() {
		return out, true
	}
	if !s.ReadUint16LengthPrefixed(&exts) {
		return nil, false
	}
	for !exts.Empty() {
		var id uint16
		var d cryptobyte.String
		if !exts.ReadUint16(&id) || !exts.ReadUint16LengthPrefixed(&d) {
			return nil, false
		}
		out[id] = d
	}
	return out, true
}
