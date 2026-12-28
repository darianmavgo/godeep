package content

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

func TestStringList(t *testing.T) {
	for in, want := range map[string]string{
		`"/a"`:                       `[/a] 0`,
		` "/a" , "/b;,\"";x="1,2";y`: `[/a /b;,"] 0`,
		`/a`:                         `[] 1 Cannot`, // a token starts with a letter
		`a, "/b", ("/c" "/d")`:       `[/b] 2 Only`,
		`"/a",`:                      `[] 1 Cannot`,
		`"/a" "/b"`:                  `[] 1 Cannot`,
		`"/a`:                        `[] 1 Cannot`,
		``:                           `[] 0`,
	} {
		out, wrong := stringList(in)
		got := fmt.Sprint(out, " ", len(wrong))
		if len(wrong) > 0 {
			got += " " + strings.Fields(wrong[0].why)[0]
		}
		if got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func FuzzStringList(f *testing.F) {
	f.Add(`"/a";q=1, b, ("c")`)
	f.Fuzz(func(t *testing.T, s string) { stringList(s) })
}

// Rules in files that the header Speculation-Rules names count as those in the
// document, with addresses relative to their file.
func TestSpeculationRulesHeader(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, ".json") && (r.Header.Get("Sec-Fetch-Dest") != "speculationrules" || r.Header.Get("Sec-Fetch-Mode") != "cors") {
			t.Errorf("%s: %v", r.URL.Path, r.Header)
		}
		mu.Unlock()
		switch r.URL.Path {
		case "/dir/good.json":
			w.Header().Set("Content-Type", "application/speculationrules+json")
			_, _ = w.Write([]byte(`{"prefetch":[{"urls":["next"]}]}`))
		case "/plain.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"prefetch":[{"urls":["/no"]}]}`))
		case "/empty.json":
			w.Header().Set("Content-Type", "application/speculationrules+json")
		case "/gone.json":
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	for _, c := range []struct {
		header, want, warns string
		depth               int
	}{
		{header: `"/dir/good.json"`, want: "/dir/good.json /dir/next"},
		{header: `"/dir/good.json"`, depth: 1},
		{header: `"/plain.json"`, want: "/plain.json", warns: `invalid MIME type "application/json"`},
		{header: `"/empty.json"`, want: "/empty.json", warns: "no data"},
		{header: `"/gone.json"`, want: "/gone.json", warns: "HTTP status 404"},
		{header: `/dir/good.json`, warns: "enclose it in quotation marks"},
	} {
		t.Run(fmt.Sprint(c.header, c.depth), func(t *testing.T) {
			mu.Lock()
			asked = nil
			mu.Unlock()
			f := fetch.New()
			defer f.Close()
			m, err := mode.Builtin().Mode("chromium162", mode.Platform())
			if err != nil {
				t.Fatal(err)
			}
			f.SetMode(m)
			p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/index", "<!doctype html><title>x</title>", Options{Fetcher: f, ViewportWidth: 800, IframeDepth: c.depth, Header: http.Header{"Speculation-Rules": {c.header}}})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var got, told string
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				p.Tick()
				mu.Lock()
				paths := slices.Clone(asked)
				mu.Unlock()
				got, told = strings.Join(paths, " "), ""
				for _, m := range p.ConsoleSnapshot() {
					told += m.Text + "\n"
				}
				if got == c.want && strings.Contains(told, c.warns) {
					break
				}
			}
			if got != c.want || !strings.Contains(told, c.warns) {
				t.Errorf("asked for %q, want %q; told %q", got, c.want, told)
			}
		})
	}
}
