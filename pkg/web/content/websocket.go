package content

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/ws"
)

// Web sockets of scripts. The script side is prelude/46_live.js.

// maxSocketMessage is the longest message that a page may get on any computer.
const maxSocketMessage = 64 << 20

// A socket is one WebSocket. What it sends waits in out, so that the messages
// leave in the order the script sent them.
type socket struct {
	number  int64 // see SocketEvent.Socket
	address string
	cancel  context.CancelFunc
	wake    chan struct{} // has a value while there is something in out

	mu  sync.Mutex
	out []socketOut
}

type socketOut struct {
	op     ws.Opcode
	data   []byte
	code   uint16 // of a close
	reason string
}

var lastSocket atomic.Int64

func (s *socket) put(o socketOut) {
	s.mu.Lock()
	s.out = append(s.out, o)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *socket) take() []socketOut {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.out
	s.out = nil
	return list
}

// socketHost is what scripts ask of web sockets: open, text, binary, close.
func (p *Page) socketHost(a []any) any {
	str := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	if len(a) < 2 {
		return nil
	}
	id := toIntAny(a[1])
	if str(0) == "open" {
		var protocols []string
		_ = json.Unmarshal([]byte(str(3)), &protocols)
		p.openSocket(id, str(2), protocols)
		return nil
	}
	s := p.sockets[id]
	if s == nil {
		return nil
	}
	switch str(0) {
	case "text":
		o := socketOut{op: ws.OpText, data: []byte(str(2))}
		p.tellSocket(SocketEvent{Kind: "sent", Socket: s.number, Data: o.data})
		s.put(o)
	case "binary":
		if b, err := base64.StdEncoding.DecodeString(str(2)); err == nil {
			e := SocketEvent{Kind: "sent", Socket: s.number, Binary: true, Data: b}
			if len(a) > 3 && a[3] == true {
				e.Data = nil // Chromium has not read a Blob yet when it tells of it
			}
			p.tellSocket(e)
			s.put(socketOut{op: ws.OpBinary, data: b})
		}
	case "close":
		s.put(socketOut{op: ws.OpClose, code: uint16(toIntAny(a[2])), reason: str(3)})
	case "stop": // it isn't open yet
		p.socketFails(s, "warn", "WebSocket is closed before the connection is established.")
		s.cancel()
	}
	return nil
}

func (p *Page) openSocket(id int, address string, protocols []string) {
	u, err := url.Parse(address)
	if err != nil {
		return // the script side has parsed it
	}
	if p.csp.Upgrades() {
		u = fetch.Upgraded(u)
		address = u.String()
	}
	if p.connectAllowed(p.csp, u, nil, p.askedAt(nil)) != nil {
		p.post(func() { _, _ = p.Runtime.Call("__wsClose", id, 1006, "", false, true) })
		return
	}
	u, blocked := p.secured(u, "websocket")
	if err := fetch.SafePort(u); err != nil {
		blocked = err
	}
	hdr := http.Header{"Cache-Control": {"no-cache"}, "Pragma": {"no-cache"}}
	if o := p.initiator(); o != "" {
		hdr.Set("Origin", o)
	}
	opts := ws.DialOptions{Header: hdr, Protocols: protocols, MaxMessageBytes: int64(p.fetcher.Mode().Most("limits.socket_message_megabytes", 1<<20, 16, maxSocketMessage>>20)) << 20}
	store := func(http.Header) {}
	if p.fetcher != nil {
		opts.Dial = p.fetcher.Dialer(p.withClient(p.ctxOrBG()), u)
		opts.Secure = p.fetcher.Secure
		if p.fetcher.Now != nil {
			opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Time: p.fetcher.Now}
		}
		if ua := p.userAgent(); ua != "" {
			hdr.Set("User-Agent", ua)
		}
		if p.fetcher.Cookies != nil {
			h := *u
			h.Scheme = strings.Replace(h.Scheme, "ws", "http", 1)
			site, jar := p.cookiesOf(&h), p.fetcher.Cookies
			store = func(answer http.Header) {
				jar.SetCookiesInPartition(&h, site, cookies.FromHeader(answer))
			}
			var parts []string
			for _, c := range p.fetcher.Cookies.CookiesInPartition(&h, p.cookiesOf(&h), p.sameSite(&h), false, http.MethodGet) {
				parts = append(parts, cookies.Pair(c))
			}
			if len(parts) > 0 {
				hdr.Set("Cookie", strings.Join(parts, "; "))
			}
		}
	}
	opts.Header = fetch.WithAddedHeaders(p.ctxOrBG(), "websocket", hdr)
	pace := fetch.SlowSocket(p.ctxOrBG(), u)
	ctx, cancel := context.WithCancel(p.ctxOrBG())
	s := &socket{number: lastSocket.Add(1), address: address, cancel: cancel, wake: make(chan struct{}, 1)}
	made := SocketEvent{Kind: "created", Socket: s.number, URL: address}
	if file, line, col, ok := p.Runtime.Where(); ok {
		made.Script, made.Line, made.Col = file, line, col
	}
	made.By = p.initiatedBy(nil)
	p.tellSocket(made)
	opts.Asked = func(text string) { p.tellSocket(SocketEvent{Kind: "request", Socket: s.number, Text: text}) }
	opts.Answered = func(status int, _ http.Header, text string) {
		if status == http.StatusSwitchingProtocols {
			p.tellSocket(SocketEvent{Kind: "answer", Socket: s.number, Text: text})
		}
	}
	if p.sockets == nil {
		p.sockets = map[int]*socket{}
	}
	p.sockets[id] = s
	p.live.Store(true)
	// tell calls fn of the script side; last is for the call that ends the socket.
	tell := func(last bool, fn string, args ...any) {
		p.post(func() {
			if last {
				delete(p.sockets, id)
			}
			_, _ = p.Runtime.Call(fn, append([]any{id}, args...)...)
		})
	}
	p.spawn(func(context.Context) {
		defer cancel()
		defer p.tellSocket(SocketEvent{Kind: "closed", Socket: s.number})
		begun := time.Now()
		dial, done := context.WithTimeout(ctx, 60*time.Second)
		var conn *ws.Conn
		err := blocked
		if err == nil {
			err = pace.Asks()
		}
		if err == nil {
			conn, err = ws.Dial(dial, address, opts)
		}
		if err == nil {
			if err = pace.Opens(dial, begun); err != nil {
				_ = conn.Close(0, "")
			}
		}
		late := dial.Err() == context.DeadlineExceeded
		done()
		e := NetworkEntry{Kind: "websocket", Method: http.MethodGet, URL: address, Status: http.StatusSwitchingProtocols, DurationMS: time.Since(begun).Milliseconds()}
		if err != nil {
			e.Status, e.Error = 0, err.Error()
		}
		p.AddNetwork(e)
		if err != nil {
			if ctx.Err() == nil {
				p.socketFails(s, "error", socketFailure(err, blocked, late))
			}
			tell(true, "__wsClose", 1006, "", false, true)
			return
		}
		store(conn.Header())
		tell(false, "__wsOpen", conn.Protocol())
		p.spawn(func(context.Context) {
			s.write(ctx, conn, pace, func(n int) { tell(false, "__wsSent", n) })
		})
		for {
			op, data, err := conn.ReadMessage()
			if err == nil {
				err = pace.Passes(ctx, len(data), false)
			}
			switch {
			case err != nil:
				if ce, ok := err.(*ws.CloseError); ok {
					tell(true, "__wsClose", int(ce.Code), ce.Reason, true, false)
				} else {
					if ws.IsProtocolError(err) {
						p.socketFails(s, "error", err.Error())
					}
					tell(true, "__wsClose", 1006, "", false, ws.IsProtocolError(err))
				}
				_ = conn.Close(0, "")
				return
			case op == ws.OpText:
				p.tellSocket(SocketEvent{Kind: "received", Socket: s.number, Data: data})
				tell(false, "__wsMsg", false, string(data))
			default:
				p.tellSocket(SocketEvent{Kind: "received", Socket: s.number, Binary: true, Data: data})
				tell(false, "__wsMsg", true, base64.StdEncoding.EncodeToString(data))
			}
		}
	})
}

// socketFails says why s doesn't go on, as WebSocketChannelImpl::Fail.
func (p *Page) socketFails(s *socket, level, reason string) {
	p.tellSocket(SocketEvent{Kind: "error", Socket: s.number, Text: reason})
	p.AddNote(FromNetwork, level, fmt.Sprintf("WebSocket connection to '%s' failed: %s", s.address, reason))
}

// socketFailure is what Chromium says of err, which kept a socket from opening.
// blocked is the browser's own reason, and late that it took too long.
func socketFailure(err, blocked error, late bool) string {
	switch {
	case ws.IsHandshakeError(err), blocked != nil && !errors.Is(blocked, fetch.ErrUnsafePort):
		return err.Error()
	case late:
		return "WebSocket opening handshake timed out"
	}
	return "Error in connection establishment: net::" + strings.TrimPrefix(fetch.ErrorCode(err), "NET::")
}

// write sends what is in out until ctx ends, and with it the connection.
func (s *socket) write(ctx context.Context, conn *ws.Conn, pace *fetch.SocketPace, sent func(int)) {
	var late <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(1001, "")
			return
		case <-late: // the server doesn't answer a close
			_ = conn.Close(0, "")
			return
		case <-s.wake:
		}
		for _, o := range s.take() {
			if o.op == ws.OpClose {
				_ = conn.SendClose(o.code, o.reason)
				t := time.NewTimer(10 * time.Second)
				defer t.Stop()
				late = t.C
				continue
			}
			if pace.Passes(ctx, len(o.data), true) == nil && conn.WriteMessage(o.op, o.data) == nil {
				sent(len(o.data))
			}
		}
	}
}
