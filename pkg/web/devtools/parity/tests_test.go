package parity

// How near the protocol is to Chromium's, measured with Chromium's own tests for it
// (third_party/blink/web_tests/inspector-protocol, and those in http/tests). Their
// harness runs in a page here and talks to Chromium 162 or to Gomium: the same
// scripts, the same pages. What a test prints is compared, and so is each answer.
//
//	DEVTOOLS_PARITY=.../third_party/blink/web_tests  the tests; without it nothing runs
//	DEVTOOLS_OUT=DIR      the results, a line for each test: a.jsonl, b.jsonl, gomium.jsonl
//	DEVTOOLS_RUN=a|b      a run of Chromium instead of Gomium, with DEVTOOLS_CHROME, its program
//	DEVTOOLS_ONLY=REGEXP  only these tests
//	go test ./pkg/web/devtools/parity -run TestParity -v -timeout 2h
//
// Runs go on where they stopped. TestParityReport compares them.

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// notHere are the tests of what opens windows of the system or needs real devices.
var notHere = regexp.MustCompile(`/(webauthn|bluetooth|device-access|digital-credentials|fedcm|model-context)/`)

// said is an answer or an event that came to a test, or what it asked.
type said struct {
	Method string          `json:"method"`
	Event  bool            `json:"event,omitempty"`
	Params json.RawMessage `json:"params,omitempty"` // of the command
	Answer json.RawMessage `json:"answer,omitempty"` // result, error or the event's params
	Failed bool            `json:"failed,omitempty"` // Answer is an error
}

type outcome struct {
	Test string `json:"test"`
	Log  string `json:"log"`
	Done bool   `json:"done"` // it came to its end
	Said []said `json:"said"`
}

// inspected is a browser that a test talks to.
type inspected interface {
	send(message []byte)
	tick()
	close()
}

// harness changes Chromium's harness: where files come from and where what it prints
// goes. In Gomium the page that a test starts with comes without commands, so that a
// test is about its own domain and not about Page and Runtime.
const harness = `<!doctype html><body><script>
window.testRunner = { dumpAsText() {}, waitUntilDone() {}, setPopupBlockingEnabled() {}, notifyDone() { __parity("done", ""); } };
window.DevToolsHost = { dummyPageURL: %[1]q, sendMessageToEmbedder(s) {
  const m = JSON.parse(s);
  if (m.method === "dispatchProtocolMessage") __parity("send", m.params[0]);
} };
window.addEventListener("load", () => {
  DevToolsAPI._log = (s) => { __parity("log", String(s)); };
  DevToolsAPI._fetch = async (at) => __parity("read", String(at));
  const start = TestRunner.prototype._start;
  TestRunner.prototype._start = async function (...a) { const r = await start.apply(this, a); __parity("started", ""); return r; };
  if (%[2]t) {
    Page.prototype._navigate = async function (at) { await DevToolsAPI._sendCommand("", "Parity.navigate", { targetId: this._targetId, url: at }); };
    Page.prototype.loadHTML = async function (html) {
      html = (0, eval)("'" + html.replace(/'/g, "\\'").replace(/\n/g, "\\n") + "'"); // it is written from a script there, whose escapes count
      await DevToolsAPI._sendCommand("", "Parity.write", { targetId: this._targetId, html });
    };
  }
}, { once: true });
</script><script src="/inspector-protocol/resources/inspector-protocol-test.js"></script>`

func tests(t *testing.T) (root string, list []string) {
	root = filepath.ToSlash(os.Getenv("DEVTOOLS_PARITY"))
	if root == "" {
		t.Skip("DEVTOOLS_PARITY doesn't name Chromium's web_tests")
	}
	only := regexp.MustCompile(os.Getenv("DEVTOOLS_ONLY"))
	for _, dir := range []string{"inspector-protocol", "http/tests/inspector-protocol"} {
		err := fs.WalkDir(os.DirFS(root), dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "resources" {
				return fs.SkipDir
			}
			// Those without an expectation are parts of others, or don't pass.
			if _, err := os.Stat(filepath.Join(root, strings.TrimSuffix(p, ".js")+"-expected.txt")); !strings.HasSuffix(p, ".js") || err != nil {
				return nil
			}
			if !notHere.MatchString(p) && only.MatchString(p) {
				list = append(list, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return root, list
}

var served = map[string]string{} // where the servers really are, by where they seem to be

// serve gives out http/tests where the tests look for it. PHP doesn't run.
func serve(t *testing.T, root string) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/parity.html" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, harness, r.FormValue("blank"), r.FormValue("gomium") != "")
			return
		}
		if strings.HasSuffix(r.URL.Path, ".php") {
			http.NotFound(w, r)
			return
		}
		name := filepath.Join(root, "http/tests", filepath.FromSlash(path.Clean("/"+r.URL.Path)))
		if i, err := os.Stat(name); err != nil || i.IsDir() {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, name)
	})
	for _, at := range []string{"127.0.0.1:8000", "127.0.0.1:8080", "127.0.0.1:8443"} {
		name := at
		if os.Getenv("DEVTOOLS_RUN") == "" { // Gomium finds them at any port, so that several can run
			at = "127.0.0.1:0"
		}
		l, err := net.Listen("tcp4", at)
		if err != nil {
			t.Fatal(err)
		}
		served[name] = l.Addr().String()
		s := &httptest.Server{Listener: l, Config: &http.Server{Handler: h}}
		if strings.HasSuffix(name, "8443") {
			s.StartTLS()
		} else {
			s.Start()
		}
		t.Cleanup(s.Close)
	}
}

// seeming is a connection to a server that seems to be elsewhere, as answers tell where they come from.
type seeming struct {
	net.Conn
	at net.Addr
}

func (s seeming) RemoteAddr() net.Addr { return s.at }

func fetcher(t *testing.T) *fetch.Fetcher {
	m, err := mode.Builtin().Mode("chromium162", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	f := &fetch.Fetcher{Cookies: cookies.NewCookieJar(), TLS: &tls.Config{InsecureSkipVerify: true}}
	f.Dial = func(ctx context.Context, network, at string) (net.Conn, error) {
		var d net.Dialer
		if host, port, _ := net.SplitHostPort(at); strings.HasSuffix(host, ".test") || host == "localhost" {
			at = "127.0.0.1:" + port
		}
		real := served[at]
		if real == "" {
			return d.DialContext(ctx, network, at)
		}
		c, err := d.DialContext(ctx, network, real)
		if err != nil {
			return nil, err
		}
		to, err := net.ResolveTCPAddr("tcp", at)
		return seeming{c, to}, err
	}
	f.SetMode(m)
	return f
}

// tell runs one test against the browser that open gives.
func tell(t *testing.T, root, name string, gomium bool, quiet time.Duration, open func(hear func([]byte)) (inspected, error)) (o outcome) {
	o.Test = name
	const at = "http://127.0.0.1:8000/"
	test, blank := at+strings.TrimPrefix(name, "http/tests/"), at+"inspector-protocol/resources/inspector-protocol-page.html"
	if !strings.HasPrefix(name, "http/") {
		test = "file:///" + strings.TrimPrefix(root, "/") + "/" + name
		blank = "file:///" + strings.TrimPrefix(root, "/") + "/http/tests/inspector-protocol/resources/inspector-protocol-page.html"
	}
	q := url.Values{"test": {test}, "blank": {blank}}
	if gomium {
		q.Set("gomium", "1")
	}
	var mu sync.Mutex
	var heard [][]byte
	last, started := time.Now(), false
	asked := map[int64]said{}
	b, err := open(func(m []byte) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, m)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	var page *content.Page
	host := func(a []any) (any, error) {
		text, _ := a[1].(string)
		switch last = time.Now(); a[0] {
		case "log":
			o.Log += text + "\n"
		case "done":
			o.Done = true
		case "started":
			started = true
		case "read":
			file := filepath.FromSlash(strings.TrimPrefix(text, "file:///"))
			if rest, ok := strings.CutPrefix(text, at); ok {
				file = filepath.Join(root, "http/tests", filepath.FromSlash(rest))
			}
			s, err := os.ReadFile(file)
			return string(s), err
		case "send":
			var m struct {
				ID     int64           `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal([]byte(text), &m); err != nil {
				return nil, err
			}
			if started {
				asked[m.ID] = said{Method: m.Method, Params: m.Params}
			}
			b.send([]byte(text))
		}
		return nil, nil
	}
	page, err = content.LoadWithOptions(t.Context(), at+"parity.html?"+q.Encode(), content.Options{ViewportWidth: 800, ViewportHeight: 600,
		Fetcher: fetcher(t), WallClock: true, Prepare: func(p *content.Page) error {
			if err := p.Runtime.Register("__parity", host); err != nil {
				return err
			}
			return p.Runtime.Eval(`globalThis.__parityHear = (s) => DevToolsAPI.dispatchMessage(s)`, "parity")
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	for end := time.Now().Add(20 * time.Second); !o.Done && time.Now().Before(end) && time.Since(last) < quiet; time.Sleep(time.Millisecond) {
		b.tick()
		mu.Lock()
		l := heard
		heard = nil
		mu.Unlock()
		for _, m := range l {
			last = time.Now()
			var in struct {
				ID     int64           `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal(m, &in); err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if s, ok := asked[in.ID]; ok && in.ID != 0 {
				if s.Answer = in.Result; in.Error != nil {
					s.Answer, s.Failed = in.Error, true
				}
				o.Said = append(o.Said, s)
				delete(asked, in.ID)
			} else if in.Method != "" && started {
				o.Said = append(o.Said, said{Method: in.Method, Event: true, Answer: in.Params})
			}
			if _, err := page.Runtime.Call("__parityHear", string(m)); err != nil {
				o.Log += "harness: " + err.Error() + "\n"
			}
		}
		page.Tick()
	}
	ids := make([]int64, 0, len(asked))
	for id := range asked {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, k int) bool { return ids[i] < ids[k] })
	for _, id := range ids { // no answer came
		o.Said = append(o.Said, asked[id])
	}
	return o
}

func outcomes(t *testing.T, name string) map[string]outcome {
	m := map[string]outcome{}
	f, err := os.Open(filepath.Join(os.Getenv("DEVTOOLS_OUT"), name+".jsonl"))
	if err != nil {
		return m
	}
	defer f.Close()
	for l := bufio.NewReader(f); ; {
		b, err := l.ReadBytes('\n')
		if err != nil {
			return m
		}
		var o outcome
		if json.Unmarshal(b, &o) == nil {
			m[o.Test] = o
		}
	}
}

func TestParity(t *testing.T) {
	root, list := tests(t)
	run := os.Getenv("DEVTOOLS_RUN")
	const quiet = 6 * time.Second
	name := run
	open := chromium
	if run == "" {
		name = "gomium"
		open = func(t *testing.T) func(func([]byte)) (inspected, error) {
			return func(hear func([]byte)) (inspected, error) { return newGomium(t, hear), nil }
		}
	}
	serve(t, root)
	have := outcomes(t, name)
	out, err := os.OpenFile(filepath.Join(os.Getenv("DEVTOOLS_OUT"), name+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	keep := func(o outcome) {
		b, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
		have[o.Test] = o
	}
	// now names the test that runs. If it is still there, that test ended the last run.
	now := filepath.Join(os.Getenv("DEVTOOLS_OUT"), name+".now")
	if b, err := os.ReadFile(now); err == nil && len(b) > 0 {
		if _, ok := have[string(b)]; !ok {
			keep(outcome{Test: string(b), Log: "it ended the browser, or held it for a minute"})
		}
	}
	to := open(t)
	for _, l := range list {
		if _, ok := have[l]; ok {
			continue
		}
		if err := os.WriteFile(now, []byte(l), 0o644); err != nil {
			t.Fatal(err)
		}
		var held *time.Timer
		if run == "" { // a page of Gomium that never lets go holds this program too
			held = time.AfterFunc(time.Minute, func() { log.Printf("%s holds it", l); os.Exit(3) })
		}
		o := tell(t, root, l, run == "", quiet, to)
		if held != nil {
			held.Stop()
		}
		keep(o)
		if testing.Verbose() && len(list) < 20 {
			t.Logf("%s, done %t\n%s", l, o.Done, o.Log)
		}
	}
	_ = os.Remove(now)
}
