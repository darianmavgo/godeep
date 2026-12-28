// Package attach lets programs outside the browser be clients of its developer tools, as
// Chromium does with --remote-debugging-port and --remote-debugging-pipe: Puppeteer and other
// tools for tests drive a browser so. Such a client can do all that the person can, and read
// their cookies. So nothing listens unless the browser is started for it, only programs on the
// same computer can connect, and no page can: the checks of Host and Origin are Chromium's
// (content/browser/devtools/devtools_http_handler.cc).
package attach

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/devtools"
	"github.com/darianmavgo/gomium/web/ws"
)

const (
	mostReceived = 100 << 20 // as Chromium
	mostUnsent   = 256 << 20
	mostHead     = 1 << 20
)

// protocol is out/Default/gen/chrome/browser/devtools/protocol.json of Chromium 162: what the
// client may ask there.
//
//go:embed protocol.json.gz
var protocol []byte

// Server answers clients on a port.
type Server struct {
	browser *devtools.Browser
	origins []string // that may connect, besides the server's own
	address string   // that it listens on
	path    string   // of the browser itself, which nobody can guess

	mu    sync.Mutex
	open  map[net.Conn]func() // how to end each connection
	ended bool
	stop  func() error
}

// Listen is where Serve can listen on a port of this computer; 0 is any free one.
func Listen(port int) (net.Listener, error) {
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if six, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port))); err == nil {
			return six, nil
		}
	}
	return l, err
}

// Serve has b answer clients on l until Close. origins are the pages that may connect, "*" for
// all (--remote-allow-origins). start runs a goroutine.
func Serve(l net.Listener, b *devtools.Browser, origins []string, start func(name string, fn func())) *Server {
	s := &Server{browser: b, address: l.Addr().String(), path: "/devtools/browser/" + uuid(), open: map[net.Conn]func(){}, stop: l.Close}
	for _, o := range origins {
		if o = strings.ToLower(strings.TrimSpace(o)); o != "" {
			s.origins = append(s.origins, o)
		}
	}
	start("devtools-port", func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			if s.ended {
				s.mu.Unlock()
				c.Close()
				return
			}
			s.open[c] = func() {}
			s.mu.Unlock()
			start("devtools-client", func() { s.client(c, start) })
		}
	})
	return s
}

// Address is that of the browser itself.
func (s *Server) Address() string { return "ws://" + s.address + s.path }

// ActivePort is what Chromium writes into the file DevToolsActivePort.
func (s *Server) ActivePort() string {
	_, port, _ := net.SplitHostPort(s.address)
	return port + "\n" + s.path
}

// Close ends all connections.
func (s *Server) Close() {
	s.mu.Lock()
	s.ended = true
	open := s.open
	s.open = nil
	s.mu.Unlock()
	_ = s.stop()
	for c, end := range open {
		end()
		c.Close()
	}
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // which never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type answer struct {
	status     int
	body, kind string
}

const jsonKind = "application/json; charset=UTF-8"

// write is HttpServerResponseInfo::Serialize with ServerWrapper's headers.
func (a answer) write(w io.Writer) error {
	head := fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Length:%d\r\nContent-Type:%s\r\n", a.status, http.StatusText(a.status), len(a.body), a.kind)
	head += "Cross-Origin-Opener-Policy:same-origin\r\nCross-Origin-Embedder-Policy:require-corp\r\nCross-Origin-Resource-Policy:same-origin\r\nX-Frame-Options:DENY\r\nContent-Security-Policy:frame-ancestors 'none'\r\n\r\n"
	_, err := io.WriteString(w, head+a.body)
	return err
}

func says(status int, text string) answer { return answer{status, text, "text/html"} }

func (s *Server) client(c net.Conn, start func(string, func())) {
	defer func() {
		s.mu.Lock()
		delete(s.open, c)
		s.mu.Unlock()
		c.Close()
	}()
	head := &io.LimitedReader{R: c}
	br := bufio.NewReaderSize(head, 1<<16)
	for {
		head.N = mostHead
		r, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		if !safeHost(r.Host) {
			if says(500, "Host header is specified and is not an IP address or localhost.").write(c) != nil {
				return
			}
		} else if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			head.N = 1 << 62 // the frames have a limit of their own
			if a := s.socket(c, br, r, start); a.status == 0 || a.write(c) != nil {
				return
			}
			continue
		} else if s.answer(r).write(c) != nil {
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil || r.Close {
			return
		}
	}
}

// safeHost is RequestIsSafeToServe. A page whose own name leads here, by a DNS server that is
// in on it, has that name as Host.
func safeHost(host string) bool {
	if host == "" {
		return true
	}
	u, err := url.Parse("https://" + host)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	name := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return true
	}
	_, err = netip.ParseAddr(name)
	return err == nil
}

// ask runs fn where the browser may be used, and waits for it.
func (s *Server) ask(fn func()) {
	done := make(chan struct{})
	s.browser.Do(func() {
		defer close(done)
		fn()
	})
	<-done
}

func (s *Server) answer(r *http.Request) (a answer) {
	at := r.RequestURI
	switch {
	case strings.HasPrefix(at, "/json"):
		s.ask(func() { a = s.json(r, at) })
		return a
	case at == "" || at == "/":
		return answer{200, "", "text/html; charset=UTF-8"}
	case !strings.HasPrefix(at, "/devtools/"):
		return says(404, "")
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(at, "/devtools/"), "?")
	data, _ := devtools.File(name) // Chromium says 200 for what it hasn't got, too
	return answer{200, string(data), kindOf(name)}
}

func kindOf(name string) string {
	kind := map[string]string{
		".html": "text/html", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript", ".png": "image/png",
		".gif": "image/gif", ".json": "application/json", ".svg": "image/svg+xml", ".avif": "image/avif",
	}[strings.ToLower(path.Ext(name))]
	if kind == "" {
		return "text/plain"
	}
	return kind
}

func (s *Server) json(r *http.Request, whole string) answer {
	at, query, _ := strings.Cut(strings.TrimPrefix(whole, "/json"), "?")
	at, _, _ = strings.Cut(at, "#")
	command, id := "list", ""
	if at != "" {
		if at[0] != '/' {
			return answer{404, "Malformed query: " + whole, jsonKind}
		}
		command, id, _ = strings.Cut(at[1:], "/")
	}
	asks := slices.DeleteFunc(strings.Split(query, "&"), func(q string) bool { return q == "" })
	forTab := slices.Contains(asks, "for_tab")
	switch command {
	case "version":
		i := s.browser.Identity()
		style := "posix"
		if runtime.GOOS == "windows" {
			style = "windows"
		}
		return answer{200, pretty(map[string]any{
			"Protocol-Version": "1.3", "WebKit-Version": "537.36 (" + i.Revision + ")", "Browser": i.Product, "File-Path-Style": style,
			"User-Agent": i.UserAgent, "V8-Version": i.V8, "webSocketDebuggerUrl": "ws://" + r.Host + s.path,
		}), jsonKind}
	case "protocol":
		z, err := gzip.NewReader(bytes.NewReader(protocol))
		if err != nil {
			return says(500, err.Error())
		}
		text, err := io.ReadAll(z)
		if err != nil {
			return says(500, err.Error())
		}
		return answer{200, string(text), jsonKind}
	case "list":
		l := []any{}
		for _, k := range s.browser.List(forTab) {
			l = append(l, describe(k, r.Host))
		}
		return answer{200, pretty(l), jsonKind}
	case "new":
		if !strings.EqualFold(r.Method, "PUT") {
			return answer{405, "Using unsafe HTTP verb " + r.Method + " to invoke /json/new. This action supports only PUT verb.", jsonKind}
		}
		address := ""
		if len(asks) > 0 {
			address = asks[0]
			if plain, err := url.PathUnescape(address); err == nil {
				address = plain
			}
			if u, err := url.Parse(address); err != nil || u.Scheme == "" {
				address = ""
			}
		}
		k, err := s.browser.Open(address)
		if err == nil && forTab {
			k, _ = s.browser.Find("tab-" + k.ID)
		}
		if err != nil {
			return answer{500, "Could not create new page", jsonKind}
		}
		return answer{200, pretty(describe(k, r.Host)), jsonKind}
	case "activate", "close":
		if _, ok := s.browser.Find(id); !ok {
			return answer{404, "No such target id: " + id, jsonKind}
		}
		do, done := s.browser.Activate, "Target activated"
		if command == "close" {
			do, done = s.browser.CloseTab, "Target is closing"
		}
		if !do(id) {
			return answer{500, "Could not " + command + " target id: " + id, jsonKind}
		}
		return answer{200, done, jsonKind}
	}
	return answer{404, "Unknown command: " + command, jsonKind}
}

func describe(k devtools.Known, host string) map[string]any {
	at := host + "/devtools/page/" + k.ID
	return map[string]any{
		"id": k.ID, "type": k.Kind, "title": escape(k.Title), "description": "", "url": k.URL,
		"webSocketDebuggerUrl": "ws://" + at, "devtoolsFrontendUrl": "/devtools/inspector.html?ws=" + at,
	}
}

// escape is base::EscapeForHTML.
func escape(s string) string {
	return strings.NewReplacer("&#34;", "&quot;").Replace(html.EscapeString(s))
}

// pretty is base::JSONWriter's with OPTIONS_PRETTY_PRINT.
func pretty(v any) string {
	var b strings.Builder
	prettyIn(&b, v, 0)
	b.WriteString(newline)
	return b.String()
}

func prettyIn(b *strings.Builder, v any, depth int) {
	switch v := v.(type) {
	case []any:
		b.WriteString("[ ")
		for i, e := range v {
			if i > 0 {
				b.WriteString(", ")
			}
			prettyIn(b, e, depth)
		}
		b.WriteString(" ]")
	case map[string]any:
		b.WriteString("{" + newline)
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		in := strings.Repeat("   ", depth+1)
		for i, k := range keys {
			if i > 0 {
				b.WriteString("," + newline)
			}
			b.WriteString(in + quote(k) + ": ")
			prettyIn(b, v[k], depth+1)
		}
		b.WriteString(newline + strings.Repeat("   ", depth) + "}")
	default:
		b.WriteString(quote(v))
	}
}

func quote(v any) string {
	text, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return strings.NewReplacer(`\u003e`, ">", `\u0026`, "&", `\u003c`, `\u003C`).Replace(string(text))
}

// socket answers a handshake, and returns when the connection is at its end. An answer with a
// status is for a client that isn't let in.
func (s *Server) socket(c net.Conn, br *bufio.Reader, r *http.Request, start func(string, func())) answer {
	if _, has := r.Header["Origin"]; has {
		origin := r.Header.Get("Origin")
		if !strings.EqualFold(origin, "http://"+s.address) && !slices.Contains(s.origins, strings.ToLower(origin)) && !slices.Contains(s.origins, "*") {
			text := fmt.Sprintf("Rejected an incoming WebSocket connection from the %s origin. Use the command line flag --remote-allow-origins=%s to allow connections from this origin or --remote-allow-origins=* to allow all origins.", origin, origin)
			log.Print(text)
			return says(403, text)
		}
	}
	at := r.RequestURI
	id, page := strings.CutPrefix(at, "/devtools/page/")
	if page {
		found := false
		s.ask(func() { _, found = s.browser.Find(id) })
		if !found {
			return says(500, "No such target id: "+id)
		}
	} else if !strings.HasPrefix(at, s.path) {
		return says(404, "")
	}
	if v := r.Header.Get("Sec-WebSocket-Version"); v != "13" && v != "8" {
		return says(500, "Invalid request format. The version is not valid.")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return says(500, "Invalid request format. Sec-WebSocket-Key is empty or isn't specified.")
	}
	if _, err := io.WriteString(c, "HTTP/1.1 101 WebSocket Protocol Handshake\r\nUpgrade: WebSocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+ws.ComputeAcceptKey(key)+"\r\n\r\n"); err != nil {
		return answer{}
	}
	conn := ws.Accept(c, br, mostReceived)
	out := newOutbox(func(m []byte) error { return conn.WriteMessage(ws.OpText, m) }, func() { conn.Close(1000, "") })
	start("devtools-send", out.run)
	var session *devtools.Session
	end := func() {}
	s.ask(func() {
		if page {
			session, end = s.browser.Connect(id, out.put, out.end)
			return
		}
		session = s.browser.NewSession(out.put)
		end = session.Close
	})
	if session == nil {
		out.end()
		return answer{}
	}
	bye := func() {
		s.browser.Do(end)
		out.end()
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		bye()
		return answer{}
	}
	s.open[c] = bye
	s.mu.Unlock()
	defer bye()
	for {
		op, m, err := conn.ReadMessage()
		if err != nil || op == ws.OpClose {
			return answer{}
		}
		session.Receive(m)
	}
}

// outbox has messages wait for the client, so that the browser never does.
type outbox struct {
	write func([]byte) error
	close func()

	mu    sync.Mutex
	queue [][]byte
	size  int
	over  bool
	wake  chan struct{}
}

func newOutbox(write func([]byte) error, close func()) *outbox {
	return &outbox{write: write, close: close, wake: make(chan struct{}, 1)}
}

func (o *outbox) put(m []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.over {
		return
	}
	o.queue = append(o.queue, m)
	if o.size += len(m); o.size > mostUnsent { // the client doesn't read
		o.queue, o.over = nil, true
	}
	o.woken()
}

func (o *outbox) woken() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// end has what is in the box go first.
func (o *outbox) end() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.over = true
	o.woken()
}

func (o *outbox) run() {
	defer o.close()
	for range o.wake {
		for {
			o.mu.Lock()
			l, over := o.queue, o.over
			o.queue, o.size = nil, 0
			o.mu.Unlock()
			if len(l) == 0 {
				if over {
					return
				}
				break
			}
			for _, m := range l {
				if o.write(m) != nil {
					o.end()
					return
				}
			}
		}
	}
}

// Pipe has b answer the one client that began the browser and has the other ends of in and out,
// with a zero byte after each message (--remote-debugging-pipe). It returns when the client has
// gone, or ctx ends.
func Pipe(ctx context.Context, b *devtools.Browser, in io.ReadCloser, out io.WriteCloser, start func(string, func())) error {
	box := newOutbox(func(m []byte) error { _, err := out.Write(append(m, 0)); return err }, func() { out.Close() })
	start("devtools-send", box.run)
	session := b.NewSession(box.put)
	defer box.end()
	defer b.Do(session.Close)
	defer context.AfterFunc(ctx, func() { in.Close() })()
	r := bufio.NewReaderSize(in, 1<<16)
	var m []byte
	for {
		part, err := r.ReadSlice(0)
		if m = append(m, part...); len(m) > mostReceived {
			return fmt.Errorf("a message of more than %d bytes", mostReceived)
		}
		switch err {
		case nil:
			session.Receive(m[:len(m)-1])
			m = m[:0]
		case bufio.ErrBufferFull:
		case io.EOF:
			return nil
		default:
			return err
		}
	}
}

const newline = "\n"
