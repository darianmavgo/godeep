package main

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

// Header is one header as it came in: its place and its letters count.
type Header struct{ Name, Value string }

// Seen is a request as it came in.
type Seen struct {
	Proto, Method, Host, Path string
	Headers                   []Header
	Body                      []byte
	Secure                    bool
}

func (s *Seen) get(name string) string {
	for _, h := range s.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

// Answer is what the server says to a request.
type Answer struct {
	Status  int
	Headers []Header
	Body    string
}

// Record is all that one browser did.
type Record struct {
	mu       sync.Mutex
	Requests []*Seen
	Hellos   []*Hello
	H2       []string // the frames that a connection starts with, up to its first request
	h2done   bool
	Report   chan []byte
}

func newRecord() *Record { return &Record{Report: make(chan []byte, 1)} }

func (r *Record) add(s *Seen) {
	r.mu.Lock()
	r.Requests = append(r.Requests, s)
	r.mu.Unlock()
}

// Server listens on this computer alone: once without TLS and once with it.
type Server struct {
	Plain, TLS net.Listener
	cert       *x509.Certificate
	rec        *Record
	answer     func(*Seen) Answer
}

// theCert is one for all servers of a run, as a process can choose what it
// trusts only once.
var theCert = sync.OnceValues(func() (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "modecheck"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    []string{"localhost", away.site, away.other}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}, nil
})

func newServer(rec *Record) (*Server, error) {
	cert, err := theCert()
	if err != nil {
		return nil, err
	}
	s := &Server{rec: rec, cert: cert.Leaf}
	if s.Plain, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
		return nil, err
	}
	if s.TLS, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
		return nil, err
	}
	conf := &tls.Config{Certificates: []tls.Certificate{*cert}, NextProtos: []string{"h2", "http/1.1"}}
	go accept(s.Plain, func(c net.Conn) { s.http1(c, bufio.NewReader(c), false) })
	go accept(s.TLS, func(c net.Conn) { s.secure(c, conf) })
	return s, nil
}

func accept(l net.Listener, fn func(net.Conn)) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			fn(c)
		}()
	}
}

func (s *Server) Close() {
	s.Plain.Close()
	s.TLS.Close()
}

// peeked gives back what was read of a connection already.
type peeked struct {
	net.Conn
	r io.Reader
}

func (p peeked) Read(b []byte) (int, error) { return p.r.Read(b) }

func (s *Server) secure(c net.Conn, conf *tls.Config) {
	var raw []byte // the ClientHello, which can be in more than one record
	head := make([]byte, 5)
	var hs []byte
	for len(hs) < 4 || len(hs) < 4+int(hs[1])<<16+int(hs[2])<<8+int(hs[3]) {
		if _, err := io.ReadFull(c, head); err != nil {
			return
		}
		body := make([]byte, int(head[3])<<8|int(head[4]))
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		raw = append(append(raw, head...), body...)
		hs = append(hs, body...)
	}
	if h, err := parseHello(hs); err == nil {
		s.rec.mu.Lock()
		s.rec.Hellos = append(s.rec.Hellos, h)
		s.rec.mu.Unlock()
	}
	tc := tls.Server(peeked{c, io.MultiReader(bytes.NewReader(raw), c)}, conf)
	if tc.Handshake() != nil {
		return
	}
	if tc.ConnectionState().NegotiatedProtocol == "h2" {
		s.http2(tc)
		return
	}
	s.http1(tc, bufio.NewReader(tc), true)
}

func (s *Server) http1(c net.Conn, br *bufio.Reader, secure bool) {
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return
		}
		q := &Seen{Proto: f[2], Method: f[0], Path: f[1], Secure: secure}
		for {
			line, err = br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			k, v, _ := strings.Cut(line, ":")
			q.Headers = append(q.Headers, Header{k, strings.TrimSpace(v)})
		}
		q.Host = q.get("Host")
		if n, _ := strconv.Atoi(q.get("Content-Length")); n > 0 {
			q.Body = make([]byte, n)
			if _, err := io.ReadFull(br, q.Body); err != nil {
				return
			}
		}
		a := s.answer(q)
		var b strings.Builder
		fmt.Fprintf(&b, "HTTP/1.1 %d OK\r\n", a.Status)
		for _, h := range a.Headers {
			fmt.Fprintf(&b, "%s: %s\r\n", h.Name, h.Value)
		}
		fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n", len(a.Body))
		if q.Method != "HEAD" {
			b.WriteString(a.Body)
		}
		if _, err := io.WriteString(c, b.String()); err != nil {
			return
		}
	}
}

func (s *Server) http2(c net.Conn) {
	pre := make([]byte, len(http2.ClientPreface))
	if _, err := io.ReadFull(c, pre); err != nil || string(pre) != http2.ClientPreface {
		return
	}
	fr := http2.NewFramer(c, c)
	fr.SetMaxReadFrameSize(1 << 20)
	if fr.WriteSettings() != nil {
		return
	}
	var start []string
	started := false
	reqs := map[uint32]*Seen{}
	var cur uint32
	dec := hpack.NewDecoder(65536, func(h hpack.HeaderField) {
		q := reqs[cur]
		switch h.Name {
		case ":method":
			q.Method = h.Value
		case ":authority":
			q.Host = h.Value
		case ":path":
			q.Path = h.Value
		}
		q.Headers = append(q.Headers, Header{h.Name, h.Value})
	})
	var out bytes.Buffer
	enc := hpack.NewEncoder(&out)
	finish := func(id uint32) error {
		q := reqs[id]
		a := s.answer(q)
		out.Reset()
		enc.WriteField(hpack.HeaderField{Name: ":status", Value: strconv.Itoa(a.Status)})
		for _, h := range a.Headers {
			enc.WriteField(hpack.HeaderField{Name: strings.ToLower(h.Name), Value: h.Value})
		}
		if err := fr.WriteHeaders(http2.HeadersFrameParam{StreamID: id, BlockFragment: out.Bytes(), EndHeaders: true, EndStream: a.Body == "" || q.Method == "HEAD"}); err != nil {
			return err
		}
		if a.Body != "" && q.Method != "HEAD" {
			for b := []byte(a.Body); ; b = b[16384:] { // the most that a frame has if nobody says otherwise
				if len(b) <= 16384 {
					return fr.WriteData(id, true, b)
				}
				if err := fr.WriteData(id, false, b[:16384]); err != nil {
					return err
				}
			}
		}
		return nil
	}
	ended := map[uint32]bool{}
	for {
		f, err := fr.ReadFrame()
		if err != nil {
			return
		}
		switch f := f.(type) {
		case *http2.SettingsFrame:
			if f.IsAck() {
				continue
			}
			if !started {
				t := "SETTINGS"
				_ = f.ForeachSetting(func(v http2.Setting) error {
					t += fmt.Sprintf(" %v=%d", v.ID, v.Val)
					return nil
				})
				start = append(start, t)
			}
			if fr.WriteSettingsAck() != nil {
				return
			}
		case *http2.WindowUpdateFrame:
			if !started && f.StreamID == 0 {
				start = append(start, fmt.Sprintf("WINDOW_UPDATE %d", f.Increment))
			}
		case *http2.PriorityFrame:
			if !started {
				start = append(start, "PRIORITY")
			}
		case *http2.HeadersFrame:
			cur = f.StreamID
			reqs[cur] = &Seen{Proto: "h2", Secure: true}
			if !started {
				started = true
				if f.HasPriority() {
					start = append(start, fmt.Sprintf("HEADERS stream=%d weight=%d exclusive=%v dep=%d", cur, int(f.Priority.Weight)+1, f.Priority.Exclusive, f.Priority.StreamDep))
				} else {
					start = append(start, fmt.Sprintf("HEADERS stream=%d", cur))
				}
				s.rec.mu.Lock()
				if !s.rec.h2done {
					s.rec.H2, s.rec.h2done = start, true
				}
				s.rec.mu.Unlock()
			}
			if _, err := dec.Write(f.HeaderBlockFragment()); err != nil {
				return
			}
			ended[cur] = f.StreamEnded()
			if f.HeadersEnded() && f.StreamEnded() {
				if finish(cur) != nil {
					return
				}
			}
		case *http2.ContinuationFrame:
			if _, err := dec.Write(f.HeaderBlockFragment()); err != nil {
				return
			}
			if f.HeadersEnded() && ended[f.StreamID] {
				if finish(f.StreamID) != nil {
					return
				}
			}
		case *http2.DataFrame:
			if q := reqs[f.StreamID]; q != nil {
				q.Body = append(q.Body, f.Data()...)
				if n := uint32(len(f.Data())); n > 0 {
					_ = fr.WriteWindowUpdate(0, n)
					_ = fr.WriteWindowUpdate(f.StreamID, n)
				}
				if f.StreamEnded() && finish(f.StreamID) != nil {
					return
				}
			}
		case *http2.PingFrame:
			if !f.IsAck() {
				_ = fr.WritePing(true, f.Data)
			}
		}
	}
}
