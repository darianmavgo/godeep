package content

import "testing"

// A picture whose width is a part of its room doesn't hold the room open.
func TestPercentPictureGivesWay(t *testing.T) {
	const img = `<img src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='1024' height='576'/%3E">`
	p := scripted(t, `<!doctype html><style>body{margin:0}.g{display:grid;grid-template-columns:repeat(3,1fr);width:600px}img{width:100%}</style>
<div class=g><div id=a>`+img+`</div><div></div><div></div></div>
<div class=g><div id=b><div style="width:100%"><a>`+img+`</a></div></div><div></div><div></div></div>
<div class=g><div id=c><span style="display:inline-block">some words that go on more lines than one in a narrow box</span></div><div></div><div></div></div>
<div style="width:2000px"><table cellpadding=0 cellspacing=0><tr><td id=d>`+img+`</table></div>`)
	for id, want := range map[string]string{"a": "200", "b": "200", "c": "200", "d": "1024"} {
		if v, _ := p.EvalConsole(`document.getElementById("` + id + `").getBoundingClientRect().width`); v != want {
			t.Errorf("%s is %s wide, not %s", id, v, want)
		}
	}
	if v, _ := p.EvalConsole(`document.documentElement.scrollWidth`); v != "2000" {
		t.Errorf("the page is %s wide, not 2000", v)
	}
}
