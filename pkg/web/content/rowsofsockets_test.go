package content

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/gomium/web/ws"
)

// limits.socket_message_megabytes: a longer message ends the connection.
func TestRowOfSocketMessages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><title>waiting</title><script>const s = new WebSocket("ws://" + location.host + "/ws"); s.onmessage = (e) => { document.title = "got " + e.data.length }; s.onclose = () => { if (document.title == "waiting") document.title = "closed" }</script>`))
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + ws.ComputeAcceptKey(r.Header.Get("Sec-WebSocket-Key")) + "\r\n\r\n")
		_ = rw.Flush()
		_ = writeTestServerFrame(conn, ws.OpText, bytes.Repeat([]byte("a"), 2<<20))
		_, _, _ = readTestClientFrame(rw.Reader) // until the page is done
	}))
	defer srv.Close()
	for value, want := range map[string]string{"1": "closed", "3": "got 2097152"} {
		f := fetch.New()
		f.SetMode(mode.Chromium().With("limits.socket_message_megabytes", value))
		p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && strings.HasPrefix(p.Title, "waiting"); time.Sleep(2 * time.Millisecond) {
			p.Tick()
		}
		if p.Title != want {
			t.Errorf("%s MB: %q, want %q", value, p.Title, want)
		}
		_ = p.Close()
		f.Close()
	}
}
