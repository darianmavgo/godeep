package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"godeep/pkg/web/cookies"
)

// TestNetworkLike compares what Network tells of each request with Chromium 162, as
// like does, but request for request: which one ends first is a matter of time.
func TestNetworkLike(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		kind, text := "text/html", ""
		switch r.URL.Path {
		case "/net":
			w.Header().Add("Set-Cookie", "a=1; Path=/")
			w.Header().Add("Set-Cookie", "b=2; Path=/; HttpOnly; SameSite=Strict")
			text = `<!doctype html><meta charset=utf-8><title>Net</title><link rel=stylesheet href=/net.css><script src=/net.js></script>` +
				"\n<img src=/pic.svg>\n<script type=module src=/mod.js></script>\n<script defer src=/late.js></script><p>Text\n<iframe src=/inner></iframe>"
		case "/net.css":
			kind, text = "text/css", "@import '/more.css';\nbody { background: url(/back.svg) }"
		case "/more.css":
			kind, text = "text/css; charset=utf-8", "p { color: red }"
		case "/net.js", "/late.js":
			kind, text = "text/javascript", "// nothing"
			if r.URL.Path == "/net.js" {
				text = `function go() {
  return fetch("/data?x=1#part", {headers: {"X-Mine": "yes"}});
}
addEventListener("load", function loaded() {
  go().then(() => {
    const x = new XMLHttpRequest;
    x.open("POST", "/post");
    x.setRequestHeader("Content-Type", "application/json");
    x.onload = async () => {
      await fetch("/moved");
      await fetch("/none");
      new Image().src = "/late.svg";
      const f = document.createElement("iframe");
      f.src = "/made";
      document.body.append(f);
      const l = document.createElement("link");
      l.rel = "prefetch";
      l.href = "/soon";
      document.head.append(l);
      const s = document.createElement("script");
      s.type = "speculationrules";
      s.text = '{"prefetch":[{"source":"list","urls":["/next"],"eagerness":"immediate"}]}';
      document.head.append(s);
    };
    x.send('{"q":1}');
  });
});`
			}
		case "/mod.js":
			kind, text = "text/javascript", "import '/dep.js';"
		case "/dep.js":
			kind, text = "text/javascript", "export {}"
		case "/pic.svg", "/back.svg", "/late.svg":
			kind, text = "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`
		case "/data", "/post":
			kind, text = "application/json", "{}"
		case "/moved":
			http.Redirect(w, r, "/data?x=2", http.StatusFound)
			return
		case "/inner":
			text = "<title>Inner</title>\n<link rel=stylesheet href=/inner.css>\n<script>function lead() { location = \"/led\"; }\nsetTimeout(lead, 50)</script>"
		case "/inner.css":
			kind, text = "text/css", "p { color: green }"
		case "/", "/soon", "/next", "/made", "/led":
			text = "<title>" + r.URL.Path + "</title>"
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", kind)
		_, _ = io.WriteString(w, text)
	}))
	defer server.Close()
	at := server.URL

	say := func(c asker) map[string]string {
		got := c.do("Network.enable", "")
		// As the frontend does, for the stacks of scripts.
		got = append(got, c.do("Page.enable", "")...)
		got = append(got, c.do("Runtime.enable", "")...)
		got = append(got, c.do("Debugger.enable", "")...)
		got = append(got, c.do("Debugger.setAsyncCallStackDepth", `{"maxDepth":32}`)...)
		got = append(got, c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/net"}`, at))...)
		for range 6 {
			got = append(got, c.run("0")...)
		}
		return byRequest(t, got, at)
	}
	file := filepath.Join("testdata", "network.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		var b strings.Builder
		l := say(newChromium(t, chromium, at+"/"))
		for _, name := range slices.Sorted(keysOf(l)) {
			fmt.Fprintf(&b, "=== %s\n%s", name, l[name])
		}
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/")
	o.byTime = true // a frame leads itself elsewhere
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	got := say(o)
	for _, part := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")[1:] {
		name, want, _ := strings.Cut(part, "\n")
		if name == "/favicon.ico" {
			continue // the window asks for it, and here is none
		}
		if d := lineDiff(got[name], want); d != "" {
			t.Errorf("%s:\n%s", name, d)
		}
		delete(got, name)
	}
	delete(got, "/favicon.ico")
	for name := range got {
		t.Errorf("%s isn't requested by Chromium", name)
	}
}

func keysOf(m map[string]string) func(func(string) bool) {
	return func(yes func(string) bool) {
		for k := range m {
			if !yes(k) {
				return
			}
		}
	}
}

// lineDiff has the lines that only one of them has.
func lineDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	long := make([][]int, len(g)+1)
	for i := range long {
		long[i] = make([]int, len(w)+1)
	}
	for i := len(g) - 1; i >= 0; i-- {
		for j := len(w) - 1; j >= 0; j-- {
			if long[i][j] = max(long[i+1][j], long[i][j+1]); g[i] == w[j] {
				long[i][j] = long[i+1][j+1] + 1
			}
		}
	}
	var l []string
	for i, j := 0, 0; i < len(g) || j < len(w); {
		switch {
		case i < len(g) && j < len(w) && g[i] == w[j]:
			i, j = i+1, j+1
		case j == len(w) || i < len(g) && long[i+1][j] >= long[i][j+1]:
			l = append(l, "Gomium   "+g[i])
			i++
		default:
			l = append(l, "Chromium "+w[j])
			j++
		}
	}
	return strings.Join(l, "\n")
}

// changing are properties that are of the run or of the browser's own name.
var changing = map[string]bool{"timestamp": true, "walltime": true, "responsetime": true, "requesttime": true, "connectionid": true, "remoteport": true,
	"scriptid": true, "user-agent": true, "sec-ch-ua": true, "date": true, "connectionreused": true, "remoteipaddress": true}

// missing are properties that Gomium doesn't tell yet.
var missing = map[string]bool{"associatedCookies": true, "blockedCookies": true, "exemptedCookies": true, "clientSecurityState": true, "cookiePartitionKey": true,
	"cookiePartitionKeyOpaque": true, "siteHasCookieInOtherPartition": true, "timing": true, "headersText": true, "alternateProtocolUsage": true,
	"parent": true, "remoteIPAddress": true, "remotePort": true}

var ownName = regexp.MustCompile(`"(User-Agent|sec-ch-ua|Date)": "[^\n,]*"`)

// byRequest are the events of Network for each address, with names in place of ids.
func byRequest(t *testing.T, got []string, site string) map[string]string {
	urls, out, extra := map[string]string{}, map[string]string{}, map[string]string{}
	sizes := map[string][2]int{}
	for _, m := range got {
		var e struct {
			Params struct {
				RequestID string
				Request   struct{ URL string }
			}
		}
		if p := &e.Params; json.Unmarshal([]byte(m), &e) == nil && p.Request.URL != "" && urls[p.RequestID] == "" {
			urls[p.RequestID] = strings.TrimPrefix(p.Request.URL, site)
		}
	}
	for _, m := range got {
		var e struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(m), &e) != nil || !strings.HasPrefix(e.Method, "Network.") || strings.HasPrefix(e.Method, "Network.policy") ||
			e.Method == "Network.resourceChangedPriority" { // Gomium asks for all with the priority that they get
			continue
		}
		id, _ := e.Params["requestId"].(string)
		if urls[id] == "" {
			continue // the page before
		}
		if e.Method == "Network.dataReceived" { // in as many parts as it may be
			for i, k := range []string{"dataLength", "encodedDataLength"} {
				n, _ := e.Params[k].(float64)
				had := sizes[id]
				had[i] += int(n)
				sizes[id] = had
			}
			continue
		}
		if n, ok := sizes[id]; ok && e.Method == "Network.loadingFinished" {
			out[id] += fmt.Sprintf("data: %d, encoded %d\n", n[0], n[1])
		}
		var walk func(v any) any
		walk = func(v any) any {
			switch v := v.(type) {
			case []any:
				for i := range v {
					v[i] = walk(v[i])
				}
			case map[string]any:
				for k, one := range v {
					switch {
					case missing[k]:
						delete(v, k)
					case changing[strings.ToLower(k)]:
						v[k] = "*"
					case k == "requestId" || k == "loaderId":
						if u := urls[fmt.Sprint(one)]; u != "" {
							v[k] = "that of " + u
						}
					case k == "frameId":
						v[k] = "F"
					default:
						v[k] = walk(one)
					}
				}
			case string:
				return strings.ReplaceAll(strings.ReplaceAll(v, site, "SITE"), strings.TrimPrefix(site, "http://"), "HOST")
			}
			return v
		}
		walk(e.Params)
		b, _ := json.MarshalIndent(e.Params, "", " ")
		to := out
		if strings.HasSuffix(e.Method, "ExtraInfo") { // they come from another process, at any time
			to = extra
		}
		to[id] += e.Method + " " + ownName.ReplaceAllString(string(b), `"$1": "*"`) + "\n"
	}
	named := map[string]string{}
	for _, id := range slices.SortedFunc(keysOf(out), func(a, b string) int { return strings.Compare(out[a], out[b]) }) {
		named[urls[id]] += out[id] + extra[id]
	}
	return named
}
