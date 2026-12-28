package content

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/ws"
)

func TestJSWebSocketEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			key := r.Header.Get("Sec-WebSocket-Key")
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", 500)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
				"Upgrade: websocket\r\n" +
				"Connection: Upgrade\r\n" +
				"Sec-WebSocket-Accept: " + ws.ComputeAcceptKey(key) + "\r\n" +
				"Sec-WebSocket-Protocol: meet-sig\r\n\r\n")
			_ = rw.Flush()

			// Echo 2 frames (text then binary), then close cleanly.
			for i := 0; i < 2; i++ {
				op, data, err := readTestClientFrame(rw.Reader)
				if err != nil {
					return
				}
				_ = writeTestServerFrame(conn, op, data)
			}
			_ = writeTestServerFrame(conn, ws.OpClose, append([]byte{0x03, 0xe8}, []byte("ok")...))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		wsURL := "ws://" + r.Host + "/ws"
		_, _ = w.Write([]byte(`<!doctype html><html><body>
			<div id="out">pending</div>
			<script>
				const ws = new WebSocket(` + `"` + wsURL + `"` + `, ["meet-sig"]);
				ws.binaryType = "arraybuffer";
				const log = [];
				ws.onopen = () => {
					log.push("open:" + ws.protocol);
					ws.send("ping-meet");
				};
				ws.onmessage = (e) => {
					if (typeof e.data === "string") {
						log.push("txt:" + e.data);
						ws.send(new Uint8Array([7, 8, 9]));
					} else {
						const u = new Uint8Array(e.data);
						log.push("bin:" + Array.from(u).join(","));
					}
				};
				ws.onclose = (e) => {
					log.push("close:" + e.code + ":" + e.reason);
					document.getElementById("out").textContent = log.join("|");
				};
			</script>
		</body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{
		Fetcher:   fetch.New(),
		WallClock: true,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-p.Runtime.Posted():
			p.Runtime.RunPosted(fn)
		case <-time.After(15 * time.Millisecond):
			p.Runtime.Tick(false)
		}
		if got := p.Doc.ByID("out").TextContent(); got != "pending" {
			want := "open:meet-sig|txt:ping-meet|bin:7,8,9|close:1000:ok"
			if got != want {
				t.Fatalf("out = %q, want %q", got, want)
			}
			// Verify DevTools network log recorded the 101 websocket upgrade.
			foundWS := false
			for _, n := range p.Network {
				if n.Kind == "websocket" && n.Status == 101 && strings.HasSuffix(n.URL, "/ws") {
					foundWS = true
					break
				}
			}
			if !foundWS {
				t.Fatalf("expected 101 websocket entry in Page.Network: %+v", p.Network)
			}
			return
		}
	}
	t.Fatalf("timed out waiting for WebSocket exchange; out=%q jsErrs=%v warnings=%v net=%+v",
		p.Doc.ByID("out").TextContent(), p.JSErrors, p.Warnings, p.Network)
}

func readTestClientFrame(br *bufio.Reader) (ws.Opcode, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return 0, nil, err
	}
	op := ws.Opcode(h[0] & 0x0f)
	masked := (h[1] & 0x80) != 0
	n := int(h[1] & 0x7f)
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

func writeTestServerFrame(w io.Writer, op ws.Opcode, payload []byte) error {
	var hdr [10]byte
	hdr[0] = 0x80 | byte(op&0x0f)
	hl := 2
	if len(payload) < 126 {
		hdr[1] = byte(len(payload))
	} else if len(payload) > 0xffff {
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(len(payload)))
		hl = 10
	} else {
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(len(payload)))
		hl = 4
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
