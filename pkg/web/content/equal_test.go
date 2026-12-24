package content

import "testing"

// Nodes are equal whatever the order of their attributes, and a track without
// a file fails to load, once. The answers are Chromium 162's.
func TestEqualNodesAndEmptyTracks(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<script>
		const make = (s) => { const d = document.createElement("div"); d.innerHTML = s; return d; };
		const eq = (a, b) => make(a).isEqualNode(make(b));
		globalThis.out = [eq('<i title=x class=y>a<b>c</b></i>', '<i class=y title=x>a<b>c</b></i>'), eq('<i class=y>a</i>', '<i class=y title="">a</i>'),
			eq('<i>a</i>', '<i>b</i>'), eq('<i>a</i>', '<b>a</b>'), eq('<i></i><!--x-->', '<i></i><!--x-->'), eq('<i></i>', '<i></i><i></i>')];
		const v = document.createElement("video"), k = document.createElement("track");
		k.default = true; k.onerror = () => out.push(k.track.mode + k.readyState); v.append(k);
		setTimeout(() => { k.src = ""; }, 50);
	</script>`, Options{Fetcher: withAAC()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got, err := p.EvalV8(t.Context(), "out.join()"); err != nil || got != "true,false,false,false,true,false,showing3" {
		t.Errorf("%s, %v", got, err)
	}
}
