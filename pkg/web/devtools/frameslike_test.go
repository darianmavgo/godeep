package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"godeep/pkg/web/cookies"
)

// TestFramesLike compares what Page and Network tell of the frames in a page with
// Chromium 162: each frame's events in their order, since the frames load side by side.
func TestFramesLike(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := ""
		switch r.URL.Path {
		case "/frames":
			text = `<!doctype html><title>Frames</title>
<iframe id=one name=first src=/a></iframe>
<iframe id=two srcdoc="<p>Hi<iframe src=/inner></iframe>"></iframe>
<iframe id=three></iframe>
<iframe id=four src=about:blank></iframe>
<iframe id=five src=/gone></iframe>`
		case "/a", "/b", "/c", "/d":
			text = "<!doctype html><title>" + r.URL.Path + "</title><p>Text<img src=" + r.URL.Path + ".svg>"
		case "/inner":
			text = "<p>Inner"
		case "/a.svg", "/b.svg", "/c.svg", "/d.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`)
			return
		case "/":
			text = "<title>Start</title>"
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, text)
	}))
	defer server.Close()
	at := server.URL
	far := strings.Replace(at, "127.0.0.1", "localhost", 1)

	say := func(c asker) string {
		l := &frameNames{t: t, site: at, far: far, frames: map[string]string{}, kids: map[string]int{}, loads: map[string]string{}, made: map[string]int{}}
		var b strings.Builder
		step := func(name string, got []string) {
			fmt.Fprintf(&b, "=== %s\n%s", name, l.events(got))
		}
		c.do("Network.enable", "")
		l.events(c.do("Page.enable", ""))
		wait := func(got []string) []string {
			for range 6 {
				got = append(got, c.run("0")...)
			}
			return got
		}
		wait(nil) // the page is there
		step("tree of a page without frames", c.do("Page.getFrameTree", ""))
		step("the page", wait(c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/frames"}`, at))))
		step("its tree", c.do("Page.getFrameTree", ""))
		for _, s := range []string{
			`one.src = "/b"`,
			`one.contentWindow.location.hash = "here"`,
			`one.contentWindow.history.pushState(1, "", "/pushed")`,
			`one.contentWindow.location.reload()`,
			`one.name = "other"`,
			`{ const f = document.createElement("iframe"); f.id = "six"; f.src = "/c"; document.body.append(f) }`,
			`{ const f = document.createElement("iframe"); f.id = "seven"; document.body.append(f); f.contentDocument.body.textContent = "x" }`,
			`{ const f = document.createElement("iframe"); f.id = "eight"; f.src = "` + far + `/c"; document.body.append(f) }`,
			`eight.src = "/d"`,
			`eight.remove()`,
			`two.srcdoc = "<p>New<iframe src=/inner></iframe>"`,
			`two.remove()`,
			`one.contentWindow.location.replace("about:blank")`,
			`{ const d = three.contentDocument; d.open(); d.write("<p>written"); d.close() }`,
			`document.body.prepend(six)`,
		} {
			step(strings.ReplaceAll(s, far, "FAR"), wait(c.run(s)))
		}
		step("the tree now", c.do("Page.getFrameTree", ""))
		step("its files", c.do("Page.getResourceTree", ""))
		step("another page", wait(c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/b"}`, at))))
		return b.String()
	}
	file := filepath.Join("testdata", "frames.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/")
	o.byTime = true // they go elsewhere by script
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	// What the two domains tell comes from two places, so that their order isn't the same.
	apart := func(s string) string {
		var page, net strings.Builder
		for l := range strings.Lines(s) {
			if strings.HasPrefix(l, "- ") {
				page.WriteString(net.String())
				net.Reset()
			}
			if strings.HasPrefix(l, "Network.") {
				net.WriteString(l)
			} else {
				page.WriteString(l)
			}
		}
		return page.String() + net.String()
	}
	for i, got := range strings.Split(say(o), "=== ") {
		want := apart(want[i])
		if got = apart(got); got != want {
			name, _, _ := strings.Cut(want, "\n")
			t.Errorf("%s:\n%s", name, lineDiff(got, want))
		}
	}
}

// frameNames gives the frames names by their places: main.2.1 is the first frame that
// came into the second of the page.
type frameNames struct {
	t         *testing.T
	site, far string
	frames    map[string]string
	kids      map[string]int
	loads     map[string]string
	made      map[string]int // loaders of a frame
}

func (l *frameNames) frame(id, parent string) string {
	if l.frames[id] == "" {
		name := "main"
		if parent != "" {
			p := l.frame(parent, "")
			l.kids[p]++
			name = p + "." + strconv.Itoa(l.kids[p])
		}
		l.frames[id] = name
	}
	return l.frames[id]
}

func (l *frameNames) loader(id, frame string) string {
	if l.loads[id] == "" {
		l.made[frame]++
		l.loads[id] = frame + " page " + strconv.Itoa(l.made[frame])
	}
	return l.loads[id]
}

func (l *frameNames) events(got []string) string {
	of := map[string]string{}
	for _, m := range got { // a frame's requests may be told before it
		var e struct {
			Params struct {
				Frame  string `json:"frameId"`
				Parent string `json:"parentFrameId"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(m), &e) == nil && e.Params.Parent != "" {
			l.frame(e.Params.Frame, e.Params.Parent)
		}
	}
	for _, m := range got {
		var e struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
			Result map[string]any `json:"result"`
		}
		d := json.NewDecoder(strings.NewReader(m))
		d.UseNumber()
		if err := d.Decode(&e); err != nil {
			l.t.Fatal(err)
		}
		if e.Method == "" {
			if tree, ok := e.Result["frameTree"].(map[string]any); ok {
				of["main"] += l.tree(tree, "")
			}
			continue
		}
		p := e.Params
		switch e.Method {
		case "Network.requestWillBeSent":
			r := p["request"].(map[string]any)
			p = map[string]any{"frameId": p["frameId"], "loaderId": p["loaderId"], "type": p["type"], "url": r["url"], "documentURL": p["documentURL"]}
		case "Network.responseReceived":
			r := p["response"].(map[string]any)
			p = map[string]any{"frameId": p["frameId"], "loaderId": p["loaderId"], "type": p["type"], "url": r["url"]}
		default:
			if !strings.HasPrefix(e.Method, "Page.") {
				continue
			}
		}
		id := ""
		if f, ok := p["frame"].(map[string]any); ok {
			id = fmt.Sprint(f["id"])
			parent, _ := f["parentId"].(string)
			l.frame(id, parent)
		} else if id, _ = p["frameId"].(string); id == "" {
			of["the page"] += e.Method + "\n"
			continue
		}
		parent, _ := p["parentFrameId"].(string)
		name := l.frame(id, parent)
		if u, _ := p["url"].(string); strings.HasSuffix(u, "/favicon.ico") {
			continue
		}
		b, _ := json.Marshal(l.plain(p, name))
		of[name] += strings.TrimPrefix(e.Method, "Page.") + " " + string(b) + "\n"
	}
	var b strings.Builder
	for _, name := range sortedKeys2(of) {
		b.WriteString("- " + name + "\n" + of[name])
	}
	return b.String()
}

func sortedKeys2(m map[string]string) []string {
	n := map[string]any{}
	for k := range m {
		n[k] = nil
	}
	return sortedKeys(n)
}

func (l *frameNames) tree(m map[string]any, in string) string {
	f := m["frame"].(map[string]any)
	parent, _ := f["parentId"].(string)
	name := l.frame(fmt.Sprint(f["id"]), parent)
	b, _ := json.Marshal(l.plain(f, name))
	s := in + string(b) + "\n"
	files, _ := m["resources"].([]any)
	var list []string
	for _, f := range files {
		f := f.(map[string]any)
		if u := l.plain(fmt.Sprint(f["url"]), "").(string); !strings.HasSuffix(u, "/favicon.ico") {
			list = append(list, fmt.Sprintf("%s  %v %v %v\n", in, f["type"], f["mimeType"], u))
		}
	}
	slices.Sort(list)
	s += strings.Join(list, "")
	kids, _ := m["childFrames"].([]any)
	for _, k := range kids {
		s += l.tree(k.(map[string]any), in+" ")
	}
	return s
}

func (l *frameNames) plain(v any, frame string) any {
	switch v := v.(type) {
	case map[string]any:
		for k, one := range v {
			switch k {
			case "timestamp", "stack", "requestId", "adFrameStatus":
				delete(v, k)
			case "frameId", "id", "parentId", "parentFrameId":
				v[k] = l.frame(fmt.Sprint(one), "")
			case "loaderId":
				v[k] = l.loader(fmt.Sprint(one), frame)
			default:
				v[k] = l.plain(one, frame)
			}
		}
	case []any:
		for i := range v {
			v[i] = l.plain(v[i], frame)
		}
	case string:
		return strings.ReplaceAll(strings.ReplaceAll(v, l.site, "SITE"), l.far, "FAR")
	}
	return v
}

// TestFrameResized: the panels ask for the sizes again when the page's view changes.
func TestFrameResized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<p>Text")
	}))
	defer server.Close()
	o := newOwn(t, server.URL+"/")
	o.b.shown = o.s.Shows
	o.do("Page.enable", "")
	for _, c := range []struct {
		w    float64
		want int
	}{{500, 1}, {500, 0}, {640, 1}} {
		o.b.page.SetViewport(c.w, 400)
		got := strings.Count(strings.Join(o.run("0"), "\n"), `"Page.frameResized"`)
		if got != c.want {
			t.Errorf("%v wide: %d events, want %d", c.w, got, c.want)
		}
	}
}
