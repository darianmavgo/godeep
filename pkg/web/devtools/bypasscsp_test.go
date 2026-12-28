package devtools

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Page.setBypassCSP has pages do without the policies of their headers and of their
// elements meta, also of those that a script adds, until it is taken back.
func TestBypassCSP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		meta := ""
		switch r.URL.Path {
		case "/header":
			w.Header().Set("Content-Security-Policy", "script-src 'none'")
		case "/meta":
			meta = `<meta http-equiv="Content-Security-Policy" content="script-src 'none'">`
		case "/later":
			meta = `<script>const m = document.createElement("meta"); m.httpEquiv = "Content-Security-Policy"; m.content = "script-src 'none'"; document.head.append(m); const s = document.createElement("script"); s.textContent = "window.ran = 42"; document.head.append(s)</script>`
			_, _ = io.WriteString(w, "<!DOCTYPE html><head>"+meta+"</head>")
			return
		}
		_, _ = io.WriteString(w, "<!DOCTYPE html><head>"+meta+"</head><body><script>window.ran = 42</script></body>")
	}))
	defer srv.Close()
	b := newTab(t, srv.URL+"/")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.ask("Page.enable", `{}`)
	check := func(when string, runs bool) {
		t.Helper()
		for _, path := range []string{"/header", "/meta", "/later"} {
			c.ask("Page.navigate", `{"url":"`+srv.URL+path+`"}`)
			if got, _ := c.ask("Runtime.evaluate", `{"expression":"window.ran === 42"}`); strings.Contains(got, "true") != runs {
				t.Errorf("%s: %s: the script of the page: %s", when, path, got)
			}
		}
	}
	check("before", false)
	c.ask("Page.setBypassCSP", `{"enabled":true}`)
	check("bypassed", true)
	c.ask("Page.setBypassCSP", `{"enabled":false}`)
	check("taken back", false)
	c.ask("Page.setBypassCSP", `{"enabled":true}`)
	c.ask("Page.disable", `{}`)
	check("Page.disable", false)
	c.ask("Page.setBypassCSP", `{"enabled":true}`)
	c.s.Close()
	c = connect(t, b)
	b.shown = c.s.Shows
	check("another client", false)
}
