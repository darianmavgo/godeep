package content

import (
	"context"
	"testing"
)

// Scripts reach the frames of the page by number.
func TestFramesByNumber(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><body><iframe name=one></iframe><p id=7></p><iframe id=two></iframe><script>
		const [a, b] = document.querySelectorAll("iframe"), was = [];
		was.push(length === 2, window.frames.length === 2, frames[0] === a.contentWindow, window[1] === b.contentWindow, window[2] === undefined);
		was.push(0 in window, !(2 in window), window[7].localName === "p", frames.one === frames[0], frames[0].length === 0);
		a.remove();
		was.push(length === 1, frames[0] === b.contentWindow, frames[1] === undefined);
		let n = 0; for (let i = 0; i < frames.length; i++) if (frames[i] === b.contentWindow) n++;
		was.push(n === 1);
		length = 5; was.push(window.length === 5);
	</script><script>window[3] = "mine"; was.push(window[3] === "mine")</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.EvalConsole("was.length + was.join().replaceAll(/true,?/g, \"\")"); err != nil || got != `"16"` {
		t.Errorf("%s %v %v", got, err, p.JSErrors)
	}
	// A script may have a variable of that name.
	p, err = LoadHTML(context.Background(), "https://example.com/", `<!doctype html><iframe></iframe><script>let length = 3; var got = length</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.EvalConsole("got"); err != nil || got != "3" {
		t.Errorf("let length: %s %v %v", got, err, p.JSErrors)
	}
}
