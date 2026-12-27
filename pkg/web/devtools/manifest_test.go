package devtools

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

// What Chromium 162 answered of each manifest of content/testdata/manifests.txt, from
// a server like this one.
func TestManifestCommands(t *testing.T) {
	parts := func(file string) (l [][2]string) {
		b, err := os.ReadFile("../content/testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range strings.Split("\n"+strings.ReplaceAll(string(b), "\r\n", "\n"), "\n=== ")[1:] {
			name, text, _ := strings.Cut(s, "\n")
			l = append(l, [2]string{name, text})
		}
		return l
	}
	cases, said := parts("manifests.txt"), parts("manifests-chromium.txt")
	icon := func(n int) []byte {
		var b bytes.Buffer
		_ = png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, n, n)))
		return b.Bytes()
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.RawQuery)
		switch {
		case strings.HasSuffix(r.URL.Path, "/page.html"):
			w.Header().Set("Content-Type", "text/html")
			link := `<link rel=manifest href="m.json?` + r.URL.RawQuery + `">`
			if err != nil {
				link = map[string]string{"gone": `<link rel=manifest href=gone.json>`}[r.URL.RawQuery]
			}
			_, _ = io.WriteString(w, "<!doctype html><title>t</title>"+link)
		case strings.HasSuffix(r.URL.Path, "/m.json") && err == nil && n < len(cases):
			_, _ = io.WriteString(w, cases[n][1])
		case strings.HasSuffix(r.URL.Path, "/icon.png"):
			_, _ = w.Write(icon(144))
		case strings.HasSuffix(r.URL.Path, "/small.png"):
			_, _ = w.Write(icon(16))
		case strings.HasSuffix(r.URL.Path, "/text.png"):
			_, _ = io.WriteString(w, "no picture")
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	same := func(got, want string) bool {
		var g, w any
		if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil {
			return got == want
		}
		if m, ok := g.(map[string]any); ok && m["data"] != nil {
			delete(m, "data")
			m["hasData"] = true
		}
		a, _ := json.Marshal(g)
		b, _ := json.Marshal(w)
		return string(a) == string(b)
	}
	for i, l := range said {
		query := strconv.Itoa(i)
		if i >= len(cases) {
			query = strings.Fields(strings.Trim(l[0], "()"))[0]
			if query == "no" {
				query = "none"
			}
		}
		b := newTab(t, s.URL+"/dir/page.html?"+query)
		c := connect(t, b)
		want := strings.Split(strings.TrimSpace(l[1]), "\n")
		commands := [][2]string{{"getAppManifest", "{}"}, {"getInstallabilityErrors", "{}"}, {"getAppId", "{}"},
			{"getAppManifest", `{"manifestId":"http://x/"}`}, {"getSubApps", "{}"}, {"getSiblingSubApps", "{}"}, {"getManifestIcons", "{}"}}
		for j, w := range want {
			if strings.HasPrefix(w, `{"code"`) {
				var e Error
				_ = json.Unmarshal([]byte(w), &e)
				w = e.Message
			}
			got, _ := c.ask("Page."+commands[j][0], commands[j][1])
			got = strings.ReplaceAll(got, s.URL, "http://127.0.0.1:1")
			if !same(got, w) {
				t.Errorf("%s: %s\n got %s\nwant %s", l[0], commands[j][0], got, w)
			}
		}
	}
}
