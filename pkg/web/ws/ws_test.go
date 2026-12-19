package ws

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func writeServerFrame(w io.Writer, fin bool, op Opcode, payload []byte) error {
	b0 := byte(op & 0x0f)
	if fin {
		b0 |= 0x80
	}
	var hdr [10]byte
	hdr[0] = b0
	n := len(payload)
	hl := 2
	switch {
	case n < 126:
		hdr[1] = byte(n)
	case n <= 0xffff:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hl = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hl = 10
	}
	if _, err := w.Write(hdr[:hl]); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := w.Write(payload)
		return err
	}
	return nil
}

func readClientFrame(br *bufio.Reader) (Opcode, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return 0, nil, err
	}
	op := Opcode(h[0] & 0x0f)
	masked := (h[1] & 0x80) != 0
	n := int(h[1] & 0x7f)
	switch n {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return 0, nil, err
		}
		n = int(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return 0, nil, err
		}
		n = int(binary.BigEndian.Uint64(ext[:]))
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(br, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(br, buf); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range buf {
			buf[i] ^= mask[i&3]
		}
	}
	return op, buf, nil
}

func TestDialTextBinaryFragmentPingAndClose(t *testing.T) {
	var gotCookie, gotOrigin string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotOrigin = r.Header.Get("Origin")
		key := r.Header.Get("Sec-WebSocket-Key")
		proto := strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")[0]
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("no hijacker")
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()

		resp := "HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + ComputeAcceptKey(key) + "\r\n" +
			"Sec-WebSocket-Protocol: " + strings.TrimSpace(proto) + "\r\n\r\n"
		_, _ = rw.WriteString(resp)
		_ = rw.Flush()

		// 1. Read client's text message, send a Ping, then echo text as 2 fragments.
		op, msg, err := readClientFrame(rw.Reader)
		if err != nil || op != OpText {
			t.Errorf("expected text frame, got op=%v err=%v", op, err)
			return
		}
		_ = writeServerFrame(conn, true, OpPing, []byte("hi"))
		mid := len(msg) / 2
		_ = writeServerFrame(conn, false, OpText, msg[:mid])
		_ = writeServerFrame(conn, true, OpContinue, msg[mid:])

		// 2. Client's ReadMessage must have replied with Pong automatically.
		op, pong, err := readClientFrame(rw.Reader)
		if err != nil || op != OpPong || string(pong) != "hi" {
			t.Errorf("expected pong 'hi', got op=%v payload=%q err=%v", op, pong, err)
			return
		}

		// 3. Echo large binary frame (>126 bytes).
		op, bin, err := readClientFrame(rw.Reader)
		if err != nil || op != OpBinary {
			t.Errorf("expected binary frame, got op=%v err=%v", op, err)
			return
		}
		_ = writeServerFrame(conn, true, OpBinary, bin)

		// 4. Send close frame.
		closePayload := append([]byte{0x03, 0xe8}, []byte("done")...)
		_ = writeServerFrame(conn, true, OpClose, closePayload)
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/signaling"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	hdr := http.Header{}
	hdr.Set("Origin", "https://meet.google.com")
	hdr.Set("Cookie", "sid=abc123")
	c, err := Dial(ctx, wsURL, DialOptions{
		Header:    hdr,
		Protocols: []string{"meet-v1", "fallback"},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close(1000, "")

	if c.Protocol() != "meet-v1" {
		t.Fatalf("Protocol = %q, want meet-v1", c.Protocol())
	}
	if gotOrigin != "https://meet.google.com" || gotCookie != "sid=abc123" {
		t.Fatalf("headers: origin=%q cookie=%q", gotOrigin, gotCookie)
	}

	if err := c.WriteText("hello-meet-signaling"); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	op, payload, err := c.ReadMessage()
	if err != nil || op != OpText || string(payload) != "hello-meet-signaling" {
		t.Fatalf("ReadMessage text: op=%v payload=%q err=%v", op, payload, err)
	}

	big := make([]byte, 2048)
	for i := range big {
		big[i] = byte(i)
	}
	if err := c.WriteBinary(big); err != nil {
		t.Fatalf("WriteBinary: %v", err)
	}
	op, payload, err = c.ReadMessage()
	if err != nil || op != OpBinary || len(payload) != len(big) || payload[1024] != big[1024] {
		t.Fatalf("ReadMessage binary: op=%v len=%d err=%v", op, len(payload), err)
	}

	_, _, err = c.ReadMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != 1000 || ce.Reason != "done" {
		t.Fatalf("expected CloseError(1000, done), got %v", err)
	}
}
