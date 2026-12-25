package content

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestStyleImports has pages with @import in all places. What they find, and what they
// ask the server for, is what Chromium 162 found and asked for: the files .json and
// .asked in testdata/imports.
func TestStyleImports(t *testing.T) {
	for _, page := range []string{"main", "csp", "quirks"} {
		for _, parts := range []bool{false, true} {
			t.Run(fmt.Sprint(page, " in parts: ", parts), func(t *testing.T) { testImports(t, page, parts) })
		}
	}
}

func testImports(t *testing.T, page string, parts bool) {
	out := make(chan string, 1)
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/out" {
			b, _ := io.ReadAll(r.Body)
			out <- string(b)
			return
		}
		if h := r.Header; r.URL.Path != "/favicon.ico" && h.Get("Sec-Fetch-Mode") != "navigate" {
			mu.Lock()
			asked = append(asked, fmt.Sprintf("%s%s | ref=%s origin=%s site=%s mode=%s", r.Host, r.URL, h.Get("Referer"), h.Get("Origin"), h.Get("Sec-Fetch-Site"), h.Get("Sec-Fetch-Mode")))
			mu.Unlock()
		}
		serveImports(w, r, parts)
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	p, _ := loadParts(t, srv.URL+"/"+page+".html", Options{})
	got := ""
	for end := time.Now().Add(20 * time.Second); got == ""; {
		select {
		case got = <-out:
		case <-time.After(5 * time.Millisecond):
			if time.Now().After(end) {
				t.Fatalf("the page has not ended: %v", p.JSErrors)
			}
			_ = p.Runtime.Settle(t.Context(), 10*time.Millisecond, time.Second)
			p.Tick()
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile("testdata/imports/" + page + name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(strings.TrimSpace(string(b)), ":PORT", port)
	}
	want := read(".json")
	if page == "main" {
		g, w := map[string]json.RawMessage{}, map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(got), &g); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(want), &w); err != nil {
			t.Fatal(err)
		}
		for k := range w {
			a, b := string(g[k]), string(w[k])
			if k == "timing" || k == "events" { // they download side by side
				a, b = sortedList(a), sortedList(b)
			}
			// The text of groups of rules is as it was written.
			if flat(a) != flat(b) {
				t.Errorf("%s:\n got %s\nwant %s", k, a, b)
			}
		}
	} else if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(asked)
	asked = slices.Compact(asked) // Chromium asks again for what failed ahead of the parser
	for _, l := range strings.Split(read(".asked"), "\n") {
		if i := slices.Index(asked, l); i >= 0 {
			asked = slices.Delete(asked, i, i+1)
		} else {
			t.Errorf("did not ask for %s", l)
		}
	}
	for _, l := range asked {
		t.Errorf("asked for %s", l)
	}
}

func flat(s string) string {
	return strings.ReplaceAll(strings.NewReplacer(" ", "", `\n`, "").Replace(s), ";}", "}")
}

func sortedList(s string) string {
	var l []string
	_ = json.Unmarshal([]byte(s), &l)
	slices.Sort(l)
	return strings.Join(l, "\n")
}

// serveImports sends the files of testdata/imports. Those for x.css have a rule for each id in the
// query.
func serveImports(w http.ResponseWriter, r *http.Request, parts bool) {
	name, q := strings.TrimPrefix(r.URL.Path, "/"), r.URL.RawQuery
	other := "http://localhost" + r.Host[strings.LastIndex(r.Host, ":"):]
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	switch name {
	case "x.css", "plain.txt", "none.css", "sniff.txt": // a rule for each id in the query
		if strings.Contains(q, "slow=") {
			time.Sleep(300 * time.Millisecond)
		}
		v := "1"
		if _, s, ok := strings.Cut(q, "v="); ok {
			v = s[:1]
		}
		switch name {
		case "x.css":
			h.Set("Content-Type", "text/css")
		case "none.css":
			h["Content-Type"] = nil
		default:
			h.Set("Content-Type", "text/plain")
		}
		if name == "sniff.txt" {
			h.Set("X-Content-Type-Options", "nosniff")
		}
		if strings.Contains(q, "p4") {
			h.Set("Access-Control-Allow-Origin", "*")
		}
		for _, id := range strings.Split(q, "&") {
			if !strings.Contains(id, "=") {
				fmt.Fprintf(w, "#%s{color:rgb(%s,0,0)}", id, v)
			}
		}
		return
	case "to-other":
		http.Redirect(w, r, other+"/x.css?"+q, 302)
		return
	case "k3.css":
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Type", "text/css")
		fmt.Fprint(w, `@import "x.css?k3";`)
		return
	case "csp.html":
		h.Set("Content-Security-Policy", "style-src 'self' 'unsafe-inline'")
	}
	b, err := os.ReadFile(filepath.Join("testdata/imports", name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.Set("Content-Type", map[string]string{".css": "text/css", ".html": "text/html; charset=utf-8"}[filepath.Ext(name)])
	s := strings.ReplaceAll(string(b), "{{other}}", other)
	if parts && strings.HasSuffix(name, ".html") {
		for _, l := range strings.SplitAfter(s, "\n") {
			io.WriteString(w, l)
			w.(http.Flusher).Flush()
			time.Sleep(3 * time.Millisecond)
		}
		return
	}
	io.WriteString(w, s)
}
