package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// TestXHRProgress has the events of an XMLHttpRequest come as in Chromium: the state 3 once,
// and again only with a further progress event, of which there is one in 50 ms. The last of
// them comes at the end, when the state is 4 already.
func TestXHRProgress(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<title>x</title>")
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		gaps := map[string][]time.Duration{"/one": {0}, "/quick": {0, 5 * time.Millisecond}, "/slow": {0, 300 * time.Millisecond}, "/empty": {}}[r.URL.Path]
		for _, gap := range gaps {
			time.Sleep(gap)
			io.WriteString(w, "ab")
			w.(http.Flusher).Flush()
		}
	}))
	defer s.Close()
	p, err := LoadWithOptions(t.Context(), s.URL, Options{ViewportWidth: 300, ViewportHeight: 200, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.EnsureJS(); err != nil {
		t.Fatal(err)
	}
	events := func(at, more string) string {
		if _, _, err := p.Runtime.EvalText(`globalThis.said = ""; globalThis.over = false;
			{ const x = new XMLHttpRequest, l = [];
			  x.onreadystatechange = () => l.push(x.readyState);
			  for (const e of ["loadstart", "progress", "load", "loadend", "abort"]) x.addEventListener(e, (v) => { l.push(e[0] + e.slice(-2) + x.readyState + (e === "progress" ? ":" + v.loaded : "")); if (e === "loadend") { said = l.join(" "); over = true; } });
			  `+more+`
			  x.open("GET", "`+at+`"); x.send(); }`, "test"); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			p.Tick()
			if over, _, _ := p.Runtime.EvalText("String(over)", "test"); over == "true" {
				break
			}
		}
		got, _, _ := p.Runtime.EvalText("said", "test")
		return got
	}
	for _, c := range []struct {
		at, more string
		want     []string // on a busy computer another of them
	}{
		{"/one", "", []string{"1 lrt1 2 3 pss3:2 4 lad4 lnd4"}},
		{"/empty", "", []string{"1 lrt1 2 4 lad4 lnd4"}},
		{"/quick", "", []string{"1 lrt1 2 3 pss3:2 pss4:4 4 lad4 lnd4", "1 lrt1 2 3 pss3:2 3 pss3:4 4 lad4 lnd4", "1 lrt1 2 3 pss3:4 4 lad4 lnd4"}},
		{"/slow", "", []string{"1 lrt1 2 3 pss3:2 3 pss3:4 4 lad4 lnd4"}},
		{"/slow", `x.addEventListener("progress", () => x.abort(), { once: true });`, []string{"1 lrt1 2 3 pss3:2 4 art4 lnd4"}},
	} {
		if got := events(c.at, c.more); !slices.Contains(c.want, got) {
			t.Errorf("%s %s: %q, not %q", c.at, c.more, got, c.want[0])
		}
	}
}
