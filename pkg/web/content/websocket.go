package content

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/ws"
)

// Web sockets of scripts. The script side is prelude/46_live.js.

// maxSocketMessage is the longest message that a page may get on any computer.
const maxSocketMessage = 64 << 20

// A socket is one WebSocket. What it sends waits in out, so that the messages
// leave in the order the script sent them.
type socket struct {
	cancel context.CancelFunc
	wake   chan struct{} // has a value while there is something in out

	mu  sync.Mutex
	out []socketOut
}

type socketOut struct {
	op     ws.Opcode
	data   []byte
	code   uint16 // of a close
	reason string
}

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
		s.put(socketOut{op: ws.OpText, data: []byte(str(2))})
	case "binary":
		if b, err := base64.StdEncoding.DecodeString(str(2)); err == nil {
			s.put(socketOut{op: ws.OpBinary, data: b})
		}
	case "close":
		s.put(socketOut{op: ws.OpClose, code: uint16(toIntAny(a[2])), reason: str(3)})
	case "stop": // it isn't open yet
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
	if p.connectAllowed(p.csp, u, nil, p.askedAt(nil)) != nil || fetch.SafePort(u) != nil {
		p.post(func() { _, _ = p.Runtime.Call("__wsClose", id, 1006, "", false, true) })
		return
	}
	u, blocked := p.secured(u, "websocket")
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
		if ua := p.fetcher.GetUserAgent(); ua != "" {
			hdr.Set("User-Agent", ua)
		}
		if p.fetcher.Cookies != nil {
			h := *u
			h.Scheme = strings.Replace(h.Scheme, "ws", "http", 1)
			site, jar := p.partition(&h), p.fetcher.Cookies
			store = func(answer http.Header) {
				jar.SetCookiesInPartition(&h, site, cookies.FromHeader(answer))
			}
			var parts []string
			for _, c := range p.fetcher.Cookies.CookiesInPartition(&h, p.partition(&h), p.sameSite(&h), false, http.MethodGet) {
				parts = append(parts, cookies.Pair(c))
			}
			if len(parts) > 0 {
				hdr.Set("Cookie", strings.Join(parts, "; "))
			}
		}
	}
	ctx, cancel := context.WithCancel(p.ctxOrBG())
	s := &socket{cancel: cancel, wake: make(chan struct{}, 1)}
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
		begun := time.Now()
		dial, done := context.WithTimeout(ctx, 60*time.Second)
		var conn *ws.Conn
		err := blocked
		if err == nil {
			conn, err = ws.Dial(dial, address, opts)
		}
		done()
		e := NetworkEntry{Kind: "websocket", Method: http.MethodGet, URL: address, Status: http.StatusSwitchingProtocols, DurationMS: time.Since(begun).Milliseconds()}
		if err != nil {
			e.Status, e.Error = 0, err.Error()
		}
		p.AddNetwork(e)
		if err != nil {
			p.AddNote(FromNetwork, "error", fmt.Sprintf("WebSocket connection to '%s' failed: %v", address, err))
			tell(true, "__wsClose", 1006, "", false, true)
			return
		}
		store(conn.Header())
		tell(false, "__wsOpen", conn.Protocol())
		p.spawn(func(context.Context) {
			s.write(ctx, conn, func(n int) { tell(false, "__wsSent", n) })
		})
		for {
			op, data, err := conn.ReadMessage()
			switch {
			case err != nil:
				if ce, ok := err.(*ws.CloseError); ok {
					tell(true, "__wsClose", int(ce.Code), ce.Reason, true, false)
				} else {
					tell(true, "__wsClose", 1006, "", false, ws.IsProtocolError(err))
				}
				_ = conn.Close(0, "")
				return
			case op == ws.OpText:
				tell(false, "__wsMsg", false, string(data))
			default:
				tell(false, "__wsMsg", true, base64.StdEncoding.EncodeToString(data))
			}
		}
	})
}

// write sends what is in out until ctx ends, and with it the connection.
func (s *socket) write(ctx context.Context, conn *ws.Conn, sent func(int)) {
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
			if conn.WriteMessage(o.op, o.data) == nil {
				sent(len(o.data))
			}
		}
	}
}
