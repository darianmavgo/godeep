package content

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// mapped makes the names of the import maps at base.
func mapped(t *testing.T, base string, maps ...string) (*moduleNames, *url.URL) {
	t.Helper()
	b, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	m := &moduleNames{}
	for _, s := range maps {
		var top any
		if err := json.Unmarshal([]byte(s), &top); err != nil {
			t.Fatal(err)
		}
		n, _, err := parseImportMap(top, b)
		if err != nil {
			t.Fatal(err)
		}
		m.merge(n)
	}
	return m, b
}

func TestImportMapNames(t *testing.T) {
	m, base := mapped(t, "https://a.test/app/", `{
		"imports": {
			"react": "./react.js", "lib/": "/lib/", "lib/deep/": "https://cdn.test/deep/", "none": null, "gone/": null, "bad/": "/bad",
			"./old.js": "./new.js", "HTTPS://A.test:443/x": "/y"
		},
		"scopes": {
			"/v1/": {"react": "/react1.js"}, "/v1/beta/": {"react": "/react2.js"}, "/one.js": {"react": "/react3.js"}
		}
	}`)
	for _, c := range []struct{ from, spec, want string }{
		{"inline 1", "react", "https://a.test/app/react.js"},
		{"inline 1", "lib/x.js", "https://a.test/lib/x.js"},
		{"inline 1", "lib/deep/x.js", "https://cdn.test/deep/x.js"},
		{"inline 1", "lib/../../x.js", ""},
		{"inline 1", "none", ""},
		{"inline 1", "gone/x.js", ""},
		{"inline 1", "bad/x.js", ""},
		{"inline 1", "vue", ""},
		{"inline 1", "", ""},
		{"inline 1", "./old.js", "https://a.test/app/new.js"},
		{"https://a.test/app/sub/m.js", "../old.js", "https://a.test/app/new.js"},
		{"https://b.test/m.js", "./old.js", "https://b.test/old.js"},
		{"inline 1", "https://a.test/x", "https://a.test/y"},
		{"https://a.test/v1/m.js", "react", "https://a.test/react1.js"},
		{"https://a.test/v1/beta/m.js", "react", "https://a.test/react2.js"},
		{"https://a.test/one.js", "react", "https://a.test/react3.js"},
		{"https://a.test/one.js.map", "react", "https://a.test/app/react.js"},
		{"https://a.test/v1/m.js", "lib/x.js", "https://a.test/lib/x.js"},
		{"inline 1", "https:b.test", "https://b.test/"},
		{"inline 1", "https:////b%2Etest//c", "https://b.test//c"},
		{"inline 1", "https://b.test:port", ""},
		{"inline 1", "data:text/javascript,1", "data:text/javascript,1"},
	} {
		got, err := m.resolve(c.from, c.spec, base)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q in %s is %q, %v; want %q", c.spec, c.from, got, err, c.want)
		}
	}
}

func TestImportMapsMerge(t *testing.T) {
	m, base := mapped(t, "https://a.test/", `{"imports": {"a": "/1.js"}}`)
	if _, err := m.resolve("inline 1", "./used.js", base); err != nil {
		t.Fatal(err)
	}
	var top any
	_ = json.Unmarshal([]byte(`{"imports": {"a": "/2.js", "b": "/b.js", "./used.js": "/other.js", "./new.js": "/other.js"}}`), &top)
	n, _, err := parseImportMap(top, base)
	if err != nil {
		t.Fatal(err)
	}
	m.merge(n)
	for spec, want := range map[string]string{"a": "/1.js", "b": "/b.js", "./used.js": "/used.js", "./new.js": "/other.js"} {
		if got, err := m.resolve("inline 1", spec, base); got != "https://a.test"+want {
			t.Errorf("%s is %s, %v; want %s", spec, got, err, want)
		}
	}
}

// An ordinary script before the import map is what most sites have.
func TestImportMapInPage(t *testing.T) {
	const good, bad = `log.push("good")`, `log.push("bad")`
	sum := sha256.Sum256([]byte(good))
	sri := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := ""
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><script>var log = []; onerror = (m) => { log.push(m); return true }</script>
<script type="importmap">{"imports": {"a": "/a.js", "good": "/good.js", "bad": "/bad.js"}, "integrity": {"/good.js": "` + sri + `", "/bad.js": "` + sri + `"}}</script>
<script type="importmap">[]</script>
<script type="importmap" src="/map.json" onerror="log.push('src')"></script>
<script type="module">import "a"; log.push(import.meta.resolve("a").endsWith("/a.js"))</script>
<script type="module">import "good"</script>
<script type="module" onerror="log.push('refused')">import "bad"</script>
<script type="module">
const s = document.createElement("script"); s.type = "importmap"; s.textContent = '{"imports": {"late": "/late.js"}}'; document.head.append(s);
await import("late"); await import("unknown").catch((e) => log.push(e.name));
document.title = JSON.stringify(log)</script>`))
			return
		case "/a.js":
			body = `log.push("a")`
		case "/late.js":
			body = `log.push("late")`
		case "/good.js":
			body = good
		case "/bad.js":
			body = bad
		default:
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := p.Doc.Title()
	want := `["Uncaught TypeError: Failed to parse import map: top-level value needs to be a JSON object.","src","a",true,"good","refused","late","TypeError"]`
	if got != want {
		t.Errorf("the page says %s; want %s", got, want)
	}
}

// A base element that a script puts in or changes counts at once.
func TestBaseFromScript(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/x/", `<!doctype html><script>
var b = document.createElement("base"); b.href = "/one/"; document.head.append(b)</script>`, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ do, want string }{
		{"", "https://a.test/one/"}, {`b.href = "/two/"`, "https://a.test/two/"},
		{`b.removeAttribute("href")`, "https://a.test/x/"}, {`b.setAttribute("href", "three/")`, "https://a.test/x/three/"},
	} {
		if err := p.Runtime.Eval(c.do, "test"); err != nil {
			t.Fatal(err)
		}
		if p.Base.String() != c.want {
			t.Errorf("after %q the base is %s, want %s", c.do, p.Base, c.want)
		}
	}
}
