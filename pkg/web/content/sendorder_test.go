package content

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// Files go out in the order of the document, those that matter less after the
// others, whichever goroutine is first.
func TestLineUp(t *testing.T) {
	p, err := Load(t.Context(), `data:text/html,<body>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	doc, err := dom.ParseString(`<!doctype html><script async src=async></script><link rel=preload as=image href=picture>
<link rel=stylesheet href=print media=print><link rel=stylesheet href=style><script src=script></script>
<img src=early><img src=dropped><script src=late></script><script type=module src=module></script>
<img src=low fetchpriority=low><script defer src=defer></script>`)
	if err != nil {
		t.Fatal(err)
	}
	var line []queued
	doc.Walk(func(n *dom.Node) {
		if n.Tag == "script" || n.Tag == "link" || n.Tag == "img" {
			p.scanned.scan(n, n.Tag == "img")
			line = append(line, queued{n: n})
		}
	})
	p.lineUp(line)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var got []string
	for _, e := range slices.Backward(line) {
		name := e.n.Get("src") + e.n.Get("href")
		if name == "dropped" {
			continue
		}
		f := p.from(e.n)
		wg.Go(func() {
			f.turn.wait(t.Context())
			if name != "low" { // which doesn't hold up others, so may come among the rest
				mu.Lock()
				got = append(got, name)
				mu.Unlock()
			}
			f.turn.end()
		})
	}
	p.endLine()
	wg.Wait()
	if s, want := strings.Join(got, " "), "style script early late module async picture print defer"; s != want {
		t.Errorf("sent %s, want %s", s, want)
	}
}
