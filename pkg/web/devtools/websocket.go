package devtools

import (
	"encoding/base64"
	"fmt"
	"strings"

	"godeep/pkg/web/content"
)

// The web sockets of Network, as Chromium's InspectorNetworkAgent reports them.

func init() { Join("Network", newSockets) }

type sockets struct {
	s    *Session
	on   bool
	stop func() // of the page that is watched
}

func newSockets(s *Session) Part {
	n := &sockets{s: s}
	return Part{
		Commands: Commands{
			"enable": func(c *Call) (any, error) {
				if !n.on {
					n.on = true
					n.watch(c.Page, false)
				}
				return nil, nil
			},
			"disable": func(*Call) (any, error) { n.on = false; n.watch(nil, false); return nil, nil },
		},
		Page: func(p *content.Page) {
			if n.on {
				n.watch(p, true)
			}
		},
		Close: func() { n.watch(nil, false) },
	}
}

// watch turns to another page, or to none. With early it also hears what happened
// before the tab showed the page.
func (n *sockets) watch(p *content.Page, early bool) {
	if n.stop != nil {
		n.stop()
		n.stop = nil
	}
	if p != nil {
		n.stop = p.WatchSockets(early, n.tell)
	}
}

func (n *sockets) tell(e content.SocketEvent) {
	about := map[string]any{"requestId": fmt.Sprintf("ws.%d", e.Socket)}
	if e.Kind != "created" {
		about["timestamp"] = Timestamp(e.Time)
	}
	switch e.Kind {
	case "created":
		about["url"] = e.URL
		if e.By != nil {
			by := map[string]any{"type": e.By.Type}
			if len(e.By.Stack) > 0 {
				by["stack"] = stackTrace(e.By.Stack)
			}
			about["initiator"] = by
		} else if e.Script != "" {
			// The tools were opened later: only the place is known, and not the calls that led there.
			about["initiator"] = map[string]any{"type": "script", "stack": map[string]any{"callFrames": []any{map[string]any{
				"functionName": "", "scriptId": "0", "url": e.Script, "lineNumber": e.Line - 1, "columnNumber": e.Col - 1}}}}
		}
		n.s.Event("Network.webSocketCreated", about)
	case "request":
		about["request"] = map[string]any{"headers": headersOf(e.Text)}
		about["wallTime"] = float64(e.Time.UnixMicro()) / 1e6
		n.s.Event("Network.webSocketWillSendHandshakeRequest", about)
	case "answer":
		line, _, _ := strings.Cut(e.Text, "\r\n")
		_, rest, _ := strings.Cut(line, " ")
		code, reason, _ := strings.Cut(rest, " ")
		var status int
		_, _ = fmt.Sscan(code, &status)
		about["response"] = map[string]any{"status": status, "statusText": reason, "headers": headersOf(e.Text), "headersText": e.Text}
		n.s.Event("Network.webSocketHandshakeResponseReceived", about)
	case "sent", "received":
		f := map[string]any{"opcode": 1, "mask": e.Kind == "sent", "payloadData": string(e.Data)}
		if e.Binary {
			f["opcode"], f["payloadData"] = 2, base64.StdEncoding.EncodeToString(e.Data)
		}
		about["response"] = f
		n.s.Event(map[string]string{"sent": "Network.webSocketFrameSent", "received": "Network.webSocketFrameReceived"}[e.Kind], about)
	case "error":
		about["errorMessage"] = e.Text
		n.s.Event("Network.webSocketFrameError", about)
	case "closed":
		n.s.Event("Network.webSocketClosed", about)
	}
}

// headersOf reads the header of an HTTP/1.1 message as Network.Headers, in which the
// values of a name that comes more than once stand on lines of their own.
func headersOf(text string) map[string]string {
	h := map[string]string{}
	_, text, _ = strings.Cut(text, "\r\n")
	for l := range strings.SplitSeq(text, "\r\n") {
		name, value, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if was, twice := h[name]; twice {
			value = was + "\n" + value
		}
		h[name] = value
	}
	return h
}
