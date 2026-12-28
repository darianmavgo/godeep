package devtools

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
	"github.com/darianmavgo/gomium/web/ws"
)

const socketPage = `<!doctype html><title>x</title><script>
function run(path, first, then) {
  return new Promise((ok) => { const s = new WebSocket("ws://" + location.host + path); s.binaryType = "arraybuffer"; s.onopen = () => first && first(s); s.onmessage = (e) => then && then(s, e); s.onclose = (e) => ok(e.code); });
}
async function all() {
  let n = 0;
  await run("/s", (s) => { s.send("héllo"); s.send(new Uint8Array([1,2,255])); s.send(new Blob(["blob"])); }, (s) => { if (++n === 3) s.close(1000, "bye"); });
  await run("/refused");
  await run("/s", (s) => s.send("bad"));
  await run("/s", (s) => s.send("drop"));
  await new Promise((ok) => { const s = new WebSocket("ws://" + location.host + "/slow"); s.onclose = ok; s.close(); });
  document.title = "done";
}
if (location.search) all();
</script>`

// socketSite serves socketPage and speaks with its sockets, over connections that
// it reads itself: asked has all that came over them.
type socketSite struct {
	at    string
	mu    sync.Mutex
	asked []string
}

func newSocketSite(t *testing.T) *socketSite {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	s := &socketSite{at: "http://" + l.Addr().String()}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *socketSite) serve(c net.Conn) {
	defer c.Close()
	var raw strings.Builder
	r := bufio.NewReader(io.TeeReader(c, &raw))
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.asked = append(s.asked, raw.String())
	s.mu.Unlock()
	switch {
	case req.URL.Path == "/slow":
		time.Sleep(200 * time.Millisecond)
		return
	case req.URL.Path == "/refused":
		_, _ = io.WriteString(c, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n")
		return
	case req.URL.Path != "/s":
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nSet-Cookie: seen=1\r\nConnection: close\r\n\r\n"+socketPage)
		return
	}
	_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nX-Two: a\r\nX-Two: b\r\nSec-WebSocket-Accept: "+ws.ComputeAcceptKey(req.Header.Get("Sec-WebSocket-Key"))+"\r\n\r\n")
	var echo []byte // all at once, after the third message
	for {
		var h [6]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		data := make([]byte, h[1]&0x7f)
		if _, err := io.ReadFull(r, data); err != nil {
			return
		}
		for i := range data {
			data[i] ^= h[2+i%4]
		}
		switch {
		case string(data) == "bad":
			_, _ = c.Write([]byte{0xC1, 1, 'x'})
			_, _ = io.Copy(io.Discard, r)
			return
		case string(data) == "drop":
			return
		}
		echo = append(append(echo, h[0], byte(len(data))), data...)
		if h[0]&15 == 8 || string(data) == "blob" {
			_, _ = c.Write(echo)
			echo = nil
		}
		if h[0]&15 == 8 {
			return
		}
	}
}

// untilDone waits for the page's title to be "done".
func (t *tab) untilDone() {
	t.t.Helper()
	for end := time.Now().Add(20 * time.Second); t.page.Title != "done"; time.Sleep(2 * time.Millisecond) {
		if t.tick(); time.Now().After(end) {
			t.t.Fatalf("the page isn't done: %v", t.page.ConsoleSnapshot())
		}
	}
}

// socketEvents is what Chromium 162.0.8227 told of the same page and answers, as
// kind and what follows its times and the socket's number.
// The calls that led to the socket are written by hand, as V8 numbers them.
var socketEvents = []string{
	`Created {"initiator":{"stack":{"callFrames":[{"columnNumber":41,"functionName":"","lineNumber":2,"scriptId":"N","url":"AT/?go"},{"columnNumber":9,"functionName":"run","lineNumber":2,"scriptId":"N","url":"AT/?go"},{"columnNumber":8,"functionName":"all","lineNumber":6,"scriptId":"N","url":"AT/?go"},{"columnNumber":21,"functionName":"","lineNumber":13,"scriptId":"N","url":"AT/?go"}]},"type":"script"},"url":"WS/s"}`,
	`WillSendHandshakeRequest`,
	`HandshakeResponseReceived`,
	`FrameSent {"response":{"mask":true,"opcode":1,"payloadData":"héllo"}}`,
	`FrameSent {"response":{"mask":true,"opcode":2,"payloadData":"AQL/"}}`,
	`FrameSent {"response":{"mask":true,"opcode":2,"payloadData":""}}`,
	`FrameReceived {"response":{"mask":false,"opcode":1,"payloadData":"héllo"}}`,
	`FrameReceived {"response":{"mask":false,"opcode":2,"payloadData":"AQL/"}}`,
	`FrameReceived {"response":{"mask":false,"opcode":2,"payloadData":"YmxvYg=="}}`,
	`Closed {}`,
	`Created`,
	`WillSendHandshakeRequest`,
	`FrameError {"errorMessage":"Error during WebSocket handshake: Unexpected response code: 404"}`,
	`Closed {}`,
	`Created`,
	`WillSendHandshakeRequest`,
	`HandshakeResponseReceived`,
	`FrameSent {"response":{"mask":true,"opcode":1,"payloadData":"bad"}}`,
	`FrameError {"errorMessage":"One or more reserved bits are on: reserved1 = 1, reserved2 = 0, reserved3 = 0"}`,
	`Closed {}`,
	`Created`,
	`WillSendHandshakeRequest`,
	`HandshakeResponseReceived`,
	`FrameSent {"response":{"mask":true,"opcode":1,"payloadData":"drop"}}`,
	`Closed {}`,
	`Created`,
	`FrameError {"errorMessage":"WebSocket is closed before the connection is established."}`,
	`Closed {}`,
}

var anyScript = regexp.MustCompile(`"scriptId":"\d+"`)

type message struct {
	Method string
	Params map[string]any
}

func TestWebSockets(t *testing.T) {
	site := newSocketSite(t)
	// The same page without tools, for what goes out.
	b := newTab(t, site.at+"/")
	b.fetcher.Cookies = cookies.NewCookieJar()
	b.Navigate(site.at + "/?go")
	b.untilDone()
	site.mu.Lock()
	without := site.asked
	site.asked = nil
	site.mu.Unlock()

	b = newTab(t, site.at+"/")
	b.fetcher.Cookies = cookies.NewCookieJar()
	var mu sync.Mutex
	var all []message
	s := NewSession(b, func(m []byte) {
		var e message
		if err := json.Unmarshal(m, &e); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(e.Method, "Network.webSocket") {
			all = append(all, e)
		}
	})
	defer s.Close()
	s.Receive([]byte(`{"id":1,"method":"Network.enable"}`))
	b.tick()
	check := func(when string) {
		t.Helper()
		b.untilDone()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		var got []string
		number := ""
		for _, e := range all {
			kind, p := strings.TrimPrefix(e.Method, "Network.webSocket"), e.Params
			id, _ := p["requestId"].(string)
			if kind == "Created" {
				if id == number {
					t.Errorf("%s: two sockets are called %s", when, id)
				}
				number = id
			} else if id != number || p["timestamp"] == nil {
				t.Errorf("%s: %s of %s at %v, not of %s", when, kind, id, p["timestamp"], number)
			}
			delete(p, "requestId")
			delete(p, "timestamp")
			text, _ := json.Marshal(p)
			text = anyScript.ReplaceAll(text, []byte(`"scriptId":"N"`))
			line := kind + " " + strings.NewReplacer(site.at, "AT", "ws"+strings.TrimPrefix(site.at, "http"), "WS").Replace(string(text))
			if i := len(got); i < len(socketEvents) && !strings.Contains(socketEvents[i], " ") {
				line = kind
			}
			got = append(got, line)
			switch kind {
			case "WillSendHandshakeRequest":
				h, _ := p["request"].(map[string]any)["headers"].(map[string]any)
				if h["Upgrade"] != "websocket" || h["Cookie"] != "seen=1" || p["wallTime"].(float64) < 1e9 {
					t.Errorf("%s: request %v", when, p)
				}
			case "HandshakeResponseReceived":
				r, _ := p["response"].(map[string]any)
				h, _ := r["headers"].(map[string]any)
				if r["status"] != 101.0 || r["statusText"] != "Switching Protocols" || h["X-Two"] != "a\nb" || !strings.HasSuffix(r["headersText"].(string), "\r\n\r\n") {
					t.Errorf("%s: answer %v", when, r)
				}
			}
		}
		// The last socket is given up while it opens: whether its request has gone by then is chance.
		if n := len(got); n > 26 {
			got = append(got[:26:26], slices.DeleteFunc(got[26:], func(s string) bool { return strings.HasPrefix(s, "WillSend") })...)
		}
		if a, b := strings.Join(got, "\n"), strings.Join(socketEvents, "\n"); a != b {
			t.Errorf("%s:\n%s\nwant\n%s", when, a, b)
		}
		all = nil
	}
	// The page is shown after its sockets have begun.
	b.shown = s.Shows
	b.Navigate(site.at + "/?go")
	check("a new page")

	site.mu.Lock()
	with := site.asked
	site.mu.Unlock()
	key := regexp.MustCompile(`Sec-WebSocket-Key: [^\r]*`)
	plain := func(l []string) string {
		var out []string
		for _, q := range l {
			lines := strings.Split(key.ReplaceAllString(q, "Sec-WebSocket-Key: K"), "\r\n")
			if strings.HasPrefix(q, "GET /slow") {
				continue
			}
			if strings.Contains(q, "Upgrade: websocket") {
				slices.Sort(lines[1:]) // Go's order of a map
			}
			out = append(out, strings.Join(lines, "\n"))
		}
		return strings.Join(out, "\n----\n")
	}
	if a, b := plain(without), plain(with); a != b {
		t.Errorf("without tools the page sends\n%s\nand with them\n%s", a, b)
	}
}
