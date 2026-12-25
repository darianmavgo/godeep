package content

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCarry(t *testing.T) {
	for _, c := range []struct {
		from, by use
		to       string
		frame    bool
		now, was bool
	}{
		{from: use{"https://a.test", true, false}, to: "https://a.test/2", now: true, was: true},
		{from: use{"https://www.a.co.uk", true, false}, to: "https://m.a.co.uk/", was: true},
		{from: use{"https://www.a.co.uk", true, false}, to: "https://m.a.co.uk/", frame: true, now: true, was: true},
		{from: use{"http://a.com", true, false}, to: "https://www.a.com/", was: true},
		{from: use{"http://a.com", true, false}, to: "https://www.a.com/", frame: true, was: true},
		{from: use{"https://a.com", false, true}, to: "https://a.com/", was: true},
		{from: use{"https://a.com", false, false}, to: "https://a.com/"},
		{from: use{"https://a.co.uk", true, true}, to: "https://b.co.uk/"},
		{from: use{"", true, true}, to: "about:blank"},
		{by: use{"https://a.com", true, false}, to: "https://b.a.com/", was: true},
		{by: use{"https://a.com", false, true}, to: "https://b.a.com/"},
	} {
		u, _ := url.Parse(c.to)
		if now, was := carry(c.from, c.by, u, c.frame); now != c.now || was != c.was {
			t.Errorf("%+v: %v %v", c, now, was)
		}
	}
}

// A page may play sound once it was clicked, or if the user often plays media
// on the site. A video without sound may at once, until it gets some.
func TestAutoplay(t *testing.T) {
	const page = `<body style="margin:0"><video id=v width=100 height=50 loop src="/a.mp4"></video><script>
		const said = [], v = document.getElementById("v"), sleep = (ms) => new Promise((r) => setTimeout(r, ms));
		const play = () => v.play().then(() => said.push("plays"), (e) => said.push(e.name));
		const go = async () => {
			const c = new AudioContext();
			await sleep(50); // it begins later, if it may
			said.push(c.state);
			await play(); v.pause();
			v.muted = true;
			await play();
			v.muted = false;
			await sleep(20);
			said.push(v.paused);
			document.title = said.join();
		};
		onload = go;
	</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.mp4" {
			http.ServeContent(w, r, "a.mp4", time.Time{}, strings.NewReader(string(beepAudio)))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()
	const never, may = "suspended,NotAllowedError,plays,true", "running,plays,plays,false"
	for _, c := range []struct {
		name       string
		engaged    func(*url.URL) bool
		want, then string
	}{
		{"no rule", nil, may, may},
		{"new site", func(*url.URL) bool { return false }, never, may},
		{"often used", func(*url.URL) bool { return true }, may, may},
	} {
		p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: withAAC(), WallClock: true, ViewportWidth: 800, ViewportHeight: 600, Engaged: c.engaged})
		if err != nil {
			t.Fatal(err)
		}
		title := func() (got string) {
			for end := time.Now().Add(10 * time.Second); got == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				p.Tick()
				p.LayoutBox(800, nil)
				if n := p.Doc.First("title"); n != nil {
					got = n.TextContent()
				}
			}
			return got
		}
		if got := title(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		p.Press(400, 300, nil)
		p.Release(400, 300, nil)
		_ = p.Eval(`document.title = ""; said.length = 0; v.pause(); go()`, "s")
		if got := title(); got != c.then {
			t.Errorf("%s, after a click: %s, want %s", c.name, got, c.then)
		}
		_ = p.Close()
	}
}
