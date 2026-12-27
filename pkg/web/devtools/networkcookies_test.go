package devtools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// cookieLines are what the server of TestNetworkCookies sets, and set when Chromium 162
// was measured with the same pages (testdata/cookies162.txt). There was "ctl=a\x01b" too:
// net/http refuses an answer with that, where Chromium refuses only the cookie.
var cookieLines = []string{
	"ok=1", "secure=1; Secure", "none=1; SameSite=None", "otherdomain=1; Domain=other.test", "suffix=1; Domain=test", "dom=1; Domain=example.test",
	"__Secure-p=1", "__Host-h=1; Secure; Path=/; Domain=example.test", "BIG=" + strings.Repeat("x", 4097), "strict=1; SameSite=Strict", "lax=1; SameSite=Lax",
	"=", "", "deep=1; Path=/deep", "http=1; HttpOnly", "old=1; Max-Age=0", "kept=1; Max-Age=100000; Priority=High", "part=1; Partitioned",
	"two=1; Secure; SameSite=None; Domain=other.test",
}

func TestNetworkCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		c, w, err := rw.(http.Hijacker).Hijack() // net/http doesn't send all of these
		if err != nil {
			return
		}
		defer c.Close()
		head := "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nConnection: close\r\n"
		if o := r.Header.Get("Origin"); o != "" {
			head += "Access-Control-Allow-Origin: " + o + "\r\nAccess-Control-Allow-Credentials: true\r\n"
		}
		if strings.HasPrefix(r.URL.Path, "/set") {
			for _, l := range cookieLines {
				head += "Set-Cookie: " + l + "\r\n"
			}
		}
		const body = "<!doctype html><title>x</title><script></script>"
		fmt.Fprintf(w, "%sContent-Length: %d\r\n\r\n%s", head, len(body), body)
		w.Flush()
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	b := newTab(t, "about:blank")
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.fetcher.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", "127.0.0.1:"+port)
	}
	type event struct {
		Method string
		Params struct {
			RequestID         string
			Request           struct{ Method, URL string }
			AssociatedCookies []struct {
				Cookie         map[string]any
				BlockedReasons []string
			}
			BlockedCookies []struct {
				Cookie         map[string]any
				CookieLine     string
				BlockedReasons []string
			}
			CookiePartitionKey *partitionKey
			Elsewhere          bool `json:"siteHasCookieInOtherPartition"`
		}
	}
	told := map[string]string{}
	names := map[string]string{}
	controls := regexp.MustCompile(`[\x00-\x1f]`)
	shown := func(c map[string]any) string {
		if c == nil {
			return "none"
		}
		if e, _ := c["expires"].(float64); e > 0 {
			if d := e - float64(time.Now().Unix()); d < 99000 || d > 101000 {
				t.Errorf("%v expires in %v seconds", c["name"], d)
			}
			c["expires"] = "later"
		}
		c["sourcePort"] = strings.Replace(fmt.Sprint(c["sourcePort"]), port, "12345", 1)
		var l []string
		for _, k := range slices.Sorted(maps.Keys(c)) {
			l = append(l, fmt.Sprintf("%s=%v", k, c[k]))
		}
		return strings.Join(l, " ")
	}
	s := NewSession(b, func(m []byte) {
		d := json.NewDecoder(strings.NewReader(string(m)))
		d.UseNumber()
		var e event
		if d.Decode(&e) != nil {
			t.Errorf("%s", m)
			return
		}
		for _, l := range e.Params.AssociatedCookies {
			numbers(l.Cookie)
		}
		for _, l := range e.Params.BlockedCookies {
			numbers(l.Cookie)
		}
		p := e.Params
		switch e.Method {
		case "Network.requestWillBeSent":
			names[p.RequestID] = p.Request.Method + " " + strings.Replace(strings.TrimPrefix(p.Request.URL, "http://"), ":"+port, "", 1)
		case "Network.requestWillBeSentExtraInfo":
			out := fmt.Sprintf("SENT %s elsewhere=%v\n", names[p.RequestID], p.Elsewhere)
			for _, c := range p.AssociatedCookies {
				if c.BlockedReasons == nil {
					t.Errorf("%s: no list of reasons", m)
				}
				out += fmt.Sprintf("  %v %s\n", c.BlockedReasons, shown(c.Cookie))
			}
			told[names[p.RequestID]+" sent"] = out
		case "Network.responseReceivedExtraInfo":
			k := p.CookiePartitionKey
			if k == nil {
				k = &partitionKey{}
			}
			out := fmt.Sprintf("GOT %s %s %v\n", names[p.RequestID], k.TopLevelSite, k.CrossSite)
			for _, c := range p.BlockedCookies {
				out += fmt.Sprintf("  %s %v %s\n", controls.ReplaceAllString(c.CookieLine[:min(40, len(c.CookieLine))], "?"), c.BlockedReasons, shown(c.Cookie))
			}
			told[names[p.RequestID]+" got"] = out
		}
	})
	defer s.Close()
	s.Receive([]byte(`{"id":1,"method":"Network.enable"}`))
	b.tick()
	run := func(last, js string) {
		if _, _, err := b.page.Runtime.EvalText(strings.ReplaceAll(`(async()=>{const g=(u,o)=>fetch('http://'+u,o).catch(e=>0);`+js+`})()`, "PORT", port), "test"); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(10 * time.Second); told[last+" got"] == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
			b.tick()
		}
	}
	b.Navigate("http://x.example.test:" + port + "/set")
	b.Navigate("http://x.example.test:" + port + "/deep/a")
	b.tick()
	run("GET other.test/set-other", `await g('x.example.test:PORT/same');await g('x.example.test:PORT/omit',{credentials:'omit'});await g('y.example.test:PORT/sibling',{credentials:'include'});await g('other.test:PORT/set-other',{credentials:'include'});`)
	b.Navigate("http://other.test:" + port + "/start")
	b.tick()
	run("GET x.example.test/img", `await g('x.example.test:PORT/cross',{credentials:'include'});await g('x.example.test:PORT/crossplain');await g('x.example.test:PORT/crosspost',{credentials:'include',method:'POST',body:'x'});new Image().src='http://x.example.test:PORT/img';`)
	want, err := os.ReadFile("testdata/cookies162.txt")
	if err != nil {
		t.Fatal(err)
	}
	parts := regexp.MustCompile(`(?m)^(SENT|GOT) (\S+ \S+)`)
	text := regexp.MustCompile(`(?m)^  ctl=.*\n`).ReplaceAllString(strings.ReplaceAll(string(want), "\r", ""), "")
	at := parts.FindAllStringSubmatchIndex(text, -1)
	for i, m := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		key := text[m[4]:m[5]] + map[string]string{"SENT": " sent", "GOT": " got"}[text[m[2]:m[3]]]
		if got, want := told[key], text[m[0]:end]; got != want {
			t.Errorf("Gomium tells\n%sand Chromium\n%s", got, want)
		}
	}
	if len(at) != 22 {
		t.Errorf("%d parts", len(at))
	}
}

// numbers has what JSON has as numbers printed as it is there.
func numbers(m map[string]any) {
	for k, v := range m {
		if n, ok := v.(json.Number); ok {
			if k == "expires" {
				m[k], _ = n.Float64()
			} else {
				m[k] = n.String()
			}
		}
	}
}
