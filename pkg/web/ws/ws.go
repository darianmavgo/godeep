// Package ws implements a pure-Go (CGO_ENABLED=0) RFC 6455 WebSocket client
// for the browser's JS WebSocket API and Google Meet signaling (GM5).
package ws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	wsGUID            = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	defaultMaxMsgSize = 8 << 20 // 8 MiB
)

// Opcode is an RFC 6455 frame opcode.
type Opcode byte

const (
	OpContinue Opcode = 0x0
	OpText     Opcode = 0x1
	OpBinary   Opcode = 0x2
	OpClose    Opcode = 0x8
	OpPing     Opcode = 0x9
	OpPong     Opcode = 0xA
)

// CloseError is returned by ReadMessage when the peer sends a Close frame.
type CloseError struct {
	Code   uint16
	Reason string
}

func (e *CloseError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("ws close %d: %s", e.Code, e.Reason)
	}
	return fmt.Sprintf("ws close %d", e.Code)
}

// DialOptions configures a WebSocket client handshake.
type DialOptions struct {
	Header          http.Header
	Protocols       []string
	TLSConfig       *tls.Config
	Secure          func(ctx context.Context, c net.Conn, conf *tls.Config) (net.Conn, error) // instead of crypto/tls
	MaxMessageBytes int64
	Dial            func(ctx context.Context, network, addr string) (net.Conn, error) // instead of a net.Dialer
}

// Conn is an active RFC 6455 WebSocket client connection.
type Conn struct {
	raw        net.Conn
	br         *bufio.Reader
	wmu        sync.Mutex
	closedMu   sync.Mutex
	closed     bool
	shut       bool // a Close frame has gone; under wmu
	maxMsgSize int64
	protocol   string
	header     http.Header
}

// Protocol returns the subprotocol selected by the server, if any.
func (c *Conn) Protocol() string { return c.protocol }

// Header is that of the answer to the handshake.
func (c *Conn) Header() http.Header { return c.header }

// Dial connects to a ws:// or wss:// endpoint and completes the RFC 6455 handshake.
func Dial(ctx context.Context, rawURL string, opts DialOptions) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("ws: invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "ws" && scheme != "wss" {
		return nil, fmt.Errorf("ws: unsupported scheme %q", u.Scheme)
	}
	host := u.Host
	if host == "" {
		return nil, errors.New("ws: missing host")
	}
	dialAddr := host
	if _, _, err := net.SplitHostPort(host); err != nil {
		if scheme == "wss" {
			dialAddr = net.JoinHostPort(host, "443")
		} else {
			dialAddr = net.JoinHostPort(host, "80")
		}
	}

	var raw net.Conn
	dial := opts.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	raw, err = dial(ctx, "tcp", dialAddr)
	if err != nil {
		return nil, fmt.Errorf("ws: dial %s: %w", dialAddr, err)
	}
	plain := raw
	stop := context.AfterFunc(ctx, func() { _ = plain.Close() })
	defer stop()
	if scheme == "wss" {
		tlsCfg := opts.TLSConfig
		if tlsCfg == nil {
			tlsCfg = &tls.Config{MinVersion: tls.VersionTLS12}
		} else {
			tlsCfg = tlsCfg.Clone()
		}
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = u.Hostname()
		}
		secure := opts.Secure
		if secure == nil {
			secure = func(ctx context.Context, c net.Conn, conf *tls.Config) (net.Conn, error) {
				t := tls.Client(c, conf)
				return t, t.HandshakeContext(ctx)
			}
		}
		tc, err := secure(ctx, raw, tlsCfg)
		if err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("ws: dial %s: %w", dialAddr, err)
		}
		raw = tc
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(deadline)
	}

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ws: rand key: %w", err)
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)

	reqPath := u.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}
	var hb strings.Builder
	fmt.Fprintf(&hb, "GET %s HTTP/1.1\r\n", reqPath)
	fmt.Fprintf(&hb, "Host: %s\r\n", host)
	hb.WriteString("Upgrade: websocket\r\n")
	hb.WriteString("Connection: Upgrade\r\n")
	hb.WriteString("Sec-WebSocket-Version: 13\r\n")
	fmt.Fprintf(&hb, "Sec-WebSocket-Key: %s\r\n", key)
	if len(opts.Protocols) > 0 {
		fmt.Fprintf(&hb, "Sec-WebSocket-Protocol: %s\r\n", strings.Join(opts.Protocols, ", "))
	}
	for k, vs := range opts.Header {
		switch strings.ToLower(k) {
		case "host", "upgrade", "connection", "sec-websocket-key", "sec-websocket-version", "sec-websocket-protocol":
			continue
		}
		for _, v := range vs {
			fmt.Fprintf(&hb, "%s: %s\r\n", k, v)
		}
	}
	hb.WriteString("\r\n")

	if _, err := io.WriteString(raw, hb.String()); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ws: write handshake: %w", err)
	}

	br := bufio.NewReader(raw)
	req := &http.Request{Method: http.MethodGet, URL: u}
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ws: read handshake: %w", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = raw.Close()
		return nil, fmt.Errorf("Error during WebSocket handshake: Unexpected response code: %d", resp.StatusCode)
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		_ = raw.Close()
		return nil, fmt.Errorf("ws: invalid Upgrade header %q", resp.Header.Get("Upgrade"))
	}
	chosen := strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Protocol"))
	switch {
	case chosen == "" && len(opts.Protocols) > 0:
		_ = raw.Close()
		return nil, errors.New("ws: sent a non-empty 'Sec-WebSocket-Protocol' header but no response was received")
	case len(resp.Header.Values("Sec-WebSocket-Protocol")) > 1, chosen != "" && !slices.Contains(opts.Protocols, chosen):
		_ = raw.Close()
		return nil, fmt.Errorf("ws: the server chose the protocol %q, which was not asked for", chosen)
	case resp.Header.Get("Sec-WebSocket-Extensions") != "":
		_ = raw.Close()
		return nil, errors.New("ws: the server uses an extension that was not asked for")
	}
	wantAccept := ComputeAcceptKey(key)
	if got := strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Accept")); got != wantAccept {
		_ = raw.Close()
		return nil, fmt.Errorf("ws: invalid Sec-WebSocket-Accept")
	}

	// Clear handshake deadline for long-lived streaming.
	_ = raw.SetDeadline(zeroTime)

	maxMsg := opts.MaxMessageBytes
	if maxMsg <= 0 {
		maxMsg = defaultMaxMsgSize
	}
	return &Conn{
		raw:        raw,
		br:         br,
		maxMsgSize: maxMsg,
		protocol:   chosen,
		header:     resp.Header,
	}, nil
}

// ComputeAcceptKey computes the RFC 6455 Sec-WebSocket-Accept value for key.
func ComputeAcceptKey(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// WriteText sends a masked text message.
func (c *Conn) WriteText(s string) error {
	return c.WriteMessage(OpText, []byte(s))
}

// WriteBinary sends a masked binary message.
func (c *Conn) WriteBinary(b []byte) error {
	return c.WriteMessage(OpBinary, b)
}

// WriteMessage sends a single masked RFC 6455 frame.
func (c *Conn) WriteMessage(op Opcode, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.isClosed() || c.shut {
		return net.ErrClosed
	}
	return c.writeFrameLocked(op, payload)
}

func (c *Conn) writeFrameLocked(op Opcode, payload []byte) error {
	var hdr [14]byte
	hdr[0] = 0x80 | byte(op&0x0f) // FIN=1
	n := len(payload)
	hdrLen := 2
	switch {
	case n < 126:
		hdr[1] = 0x80 | byte(n)
	case n <= 0xffff:
		hdr[1] = 0x80 | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hdrLen = 4
	default:
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hdrLen = 10
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	copy(hdr[hdrLen:hdrLen+4], mask[:])
	hdrLen += 4

	buf := make([]byte, hdrLen+n)
	copy(buf[:hdrLen], hdr[:hdrLen])
	for i := 0; i < n; i++ {
		buf[hdrLen+i] = payload[i] ^ mask[i&3]
	}
	_, err := c.raw.Write(buf)
	return err
}

// ReadMessage reads the next complete text or binary message, reassembling
// fragmented frames and handling control frames (Ping/Pong/Close).
func (c *Conn) ReadMessage() (Opcode, []byte, error) {
	var msgOp Opcode
	var msg []byte
	for {
		fin, op, payload, err := c.readFrame()
		if err != nil {
			return 0, nil, err
		}
		switch op {
		case OpPing:
			c.wmu.Lock()
			if !c.isClosed() && !c.shut {
				_ = c.writeFrameLocked(OpPong, payload)
			}
			c.wmu.Unlock()
			continue
		case OpPong:
			continue
		case OpClose:
			code := uint16(1005)
			reason := ""
			if len(payload) == 1 {
				return 0, nil, c.broken("a Close frame with a body of one byte")
			}
			if len(payload) >= 2 {
				code = binary.BigEndian.Uint16(payload[:2])
				reason = string(payload[2:])
				if code < 1000 || code > 4999 || code >= 1004 && code <= 1006 || code >= 1015 && code < 3000 || !utf8.ValidString(reason) {
					return 0, nil, c.broken("a Close frame with a bad code or reason")
				}
			}
			_ = c.Close(code, reason)
			return OpClose, nil, &CloseError{Code: code, Reason: reason}
		case OpText, OpBinary:
			if msgOp != 0 {
				return 0, nil, c.broken("an unexpected data frame mid-fragment")
			}
			msgOp = op
			msg = payload
		case OpContinue:
			if msgOp == 0 {
				return 0, nil, c.broken("an unexpected continuation frame")
			}
			if int64(len(msg)+len(payload)) > c.maxMsgSize {
				return 0, nil, c.broken("a message that is too long")
			}
			msg = append(msg, payload...)
		default:
			return 0, nil, c.broken("an unknown opcode")
		}
		if fin {
			if msgOp == OpText && !utf8.Valid(msg) {
				return 0, nil, c.broken("a text message that is not UTF-8")
			}
			return msgOp, msg, nil
		}
	}
}

func (c *Conn) readFrame() (fin bool, op Opcode, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(c.br, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin = (h[0] & 0x80) != 0
	op = Opcode(h[0] & 0x0f)
	masked := (h[1] & 0x80) != 0
	length := int64(h[1] & 0x7f)
	switch {
	case h[0]&0x70 != 0:
		return false, 0, nil, c.broken("a frame with reserved bits")
	case masked:
		return false, 0, nil, c.broken("a masked frame from the server")
	case op >= OpClose && (!fin || length > 125):
		return false, 0, nil, c.broken("a control frame that is too long or in parts")
	}
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = int64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		u64 := binary.BigEndian.Uint64(ext[:])
		if u64 > uint64(c.maxMsgSize) {
			return false, 0, nil, c.broken("a frame that is too long")
		}
		length = int64(u64)
	}
	if length > c.maxMsgSize {
		return false, 0, nil, c.broken("a frame that is too long")
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(c.br, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	if length > 0 {
		payload = make([]byte, length)
		if _, err = io.ReadFull(c.br, payload); err != nil {
			return false, 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i&3]
			}
		}
	}
	return fin, op, payload, nil
}

// Close sends a Close frame (when code != 0) and closes the underlying TCP/TLS socket.
func (c *Conn) Close(code uint16, reason string) error {
	c.closedMu.Lock()
	if c.closed {
		c.closedMu.Unlock()
		return nil
	}
	c.closed = true
	c.closedMu.Unlock()

	if code != 0 {
		_ = c.SendClose(code, reason)
	}
	return c.raw.Close()
}

// SendClose sends a Close frame, once, and leaves the connection for the answer
// of the server. The code 1005 stands for none.
func (c *Conn) SendClose(code uint16, reason string) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.shut {
		return nil
	}
	c.shut = true
	if code == 1005 {
		return c.writeFrameLocked(OpClose, nil)
	}
	if len(reason) > 123 {
		reason = strings.ToValidUTF8(reason[:123], "")
	}
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload[:2], code)
	copy(payload[2:], reason)
	return c.writeFrameLocked(OpClose, payload)
}

type protocolError string

func (e protocolError) Error() string { return "ws: the server sent " + string(e) }

// IsProtocolError reports whether err is about what the server sent, and not the
// connection.
func IsProtocolError(err error) bool {
	var e protocolError
	return errors.As(err, &e)
}

// broken ends the connection for something the server may not send.
func (c *Conn) broken(what string) error {
	_ = c.SendClose(1002, "")
	return protocolError(what)
}

func (c *Conn) isClosed() bool {
	c.closedMu.Lock()
	defer c.closedMu.Unlock()
	return c.closed
}
