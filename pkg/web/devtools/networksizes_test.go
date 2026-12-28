package devtools

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// TestNetworkSizes compares how much the Network panel says has come over HTTP/2 with
// testdata/sizes.txt, what Chromium 162 said of the same answers.
func TestNetworkSizes(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h["Date"] = nil // its length isn't always the same
		h.Set("Content-Type", "text/plain")
		switch r.URL.Path {
		case "/":
			h.Set("Content-Type", "text/html")
			io.WriteString(rw, `<!doctype html><link rel=icon href="data:,"><body>x`)
		case "/small":
			io.WriteString(rw, "small")
		case "/big":
			for range 30 {
				_, _ = rw.Write(make([]byte, 4096))
			}
		case "/parts":
			for range 3 {
				io.WriteString(rw, "part")
				rw.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
			}
		case "/empty":
			rw.WriteHeader(204)
		case "/redirect":
			http.Redirect(rw, r, "/small", 302)
		case "/early":
			h.Set("X-Early", "yes")
			rw.WriteHeader(103)
			io.WriteString(rw, "late")
		case "/long":
			for i := range 30 {
				h.Set(fmt.Sprint("X-Long-", i), strings.Repeat("~", 1000))
			}
			io.WriteString(rw, "long")
		case "/trailer":
			h.Set("Trailer", "X-End")
			io.WriteString(rw, "body")
			h.Set("X-End", "yes")
		case "/missing":
			rw.WriteHeader(404)
		}
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	ask := func(c asker, begin func()) string {
		c.do("Network.enable", "")
		begin()
		var got []string
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			got = append(got, c.run("0")...)
		}
		got = append(got, c.run(`(async()=>{for(const p of ["small","small","big","parts","empty","redirect","early","long","trailer","missing"])await(await fetch("/"+p)).text();await fetch("/small",{method:"HEAD"});await fetch("/small",{method:"POST",body:"x"})})();0`)...)
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			got = append(got, c.run("0")...)
		}
		var b strings.Builder
		asked := map[string]string{}
		of := func(r struct{ URL, Protocol string }) string {
			u, _ := url.Parse(r.URL)
			return u.Path
		}
		for _, m := range got {
			var e struct {
				Method string
				Params struct {
					RequestID                  string
					EncodedDataLength          int
					Request                    struct{ Method string }
					Response, RedirectResponse *struct {
						URL, Protocol     string
						EncodedDataLength int
					}
				}
			}
			if json.Unmarshal([]byte(m), &e) != nil {
				continue
			}
			p := e.Params
			if r := p.RedirectResponse; r != nil {
				fmt.Fprintf(&b, "%s leads on: %d over %s\n", of(struct{ URL, Protocol string }{r.URL, r.Protocol}), r.EncodedDataLength, r.Protocol)
			}
			switch e.Method {
			case "Network.requestWillBeSent":
				asked[p.RequestID] = p.Request.Method
			case "Network.responseReceived":
				if r := p.Response; r.Protocol == "h2" {
					asked[p.RequestID] += " " + of(struct{ URL, Protocol string }{r.URL, r.Protocol})
					fmt.Fprintf(&b, "%s: headers %d\n", asked[p.RequestID], r.EncodedDataLength)
				}
			case "Network.loadingFinished":
				if strings.Contains(asked[p.RequestID], " ") {
					fmt.Fprintf(&b, "%s: all %d\n", asked[p.RequestID], p.EncodedDataLength)
				}
			}
		}
		return b.String()
	}
	const file = "testdata/sizes.txt"
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		c := newChromium(t, path, "about:blank")
		said := ask(c, func() {
			c.do("Security.setIgnoreCertificateErrors", `{"ignore":true}`)
			c.do("Page.navigate", `{"url":"`+s.URL+`/"}`)
		})
		if err := os.WriteFile(file, []byte(said), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	first := site(t, map[string]string{"/": "first"})
	o := &own{t: t, b: newTab(t, "")}
	o.b.fetcher.TLS = &tls.Config{RootCAs: roots}
	o.b.Navigate(first + "/")
	o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
	o.b.shown = o.s.Shows
	defer o.s.Close()
	o.b.shown = o.s.Shows
	got := ask(o, func() { o.do("Page.navigate", `{"url":"`+s.URL+`/"}`) })
	if want := strings.ReplaceAll(string(b), "\r", ""); got != want {
		t.Errorf("--- got\n%s--- in Chromium\n%s", got, want)
	}
}
