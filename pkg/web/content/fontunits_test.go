package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"
)

const fontUnitPage = `<!doctype html><html style="line-height:30px"><style>
@font-face{font-family:G;src:url(g.ttf)}
body{margin:0;font:20px/1.5 G} div{height:1px}
#a{width:10ch} #b{width:calc(100px + 2ch)} #c{width:10ex} #d{width:10cap} #e{width:2ic} #f{width:2lh} #g{width:2rlh}
#h{font-size:2ch;width:10ch} #i{line-height:2lh;width:1lh} #j{line-height:normal;width:2lh} #k{margin:0 1ch 0 2ch;width:1px}
#l{--w:4ch;width:var(--w);font-size:40px} #m{width:max(1ch,2ex)} #n::before{content:"2ch";display:block;width:3ch;height:1px}
#o{display:grid;grid-template-columns:3ch 1fr} #q{letter-spacing:5px;width:10ch} #r{font-family:monospace;font-size:20px;width:max-content;height:auto}
</style><body><div id=a></div><div id=b></div><div id=c></div><div id=d></div><div id=e></div><div id=f></div><div id=g></div>
<div id=h></div><div id=i></div><div id=j></div><div id=k></div><div id=l></div><div id=m></div><div id=n></div><div id=o><i></i><i></i></div><div id=q></div>
<x-s id=s><template shadowrootmode=open><style>p{width:5ch;margin:0}</style><p></p></template></x-s>
<script>
const $ = (id) => document.getElementById(id), px = (v) => Math.round(parseFloat(v) * 2) / 2, w = (e) => px(getComputedStyle(e).width);
const all = () => [..."abcdefghijklmq"].map((id) => id + w($(id))).join(" ") + " k" + px(getComputedStyle($("k")).marginLeft) + "," + px(getComputedStyle($("k")).marginRight) +
	" n" + px(getComputedStyle($("n"), "::before").width) + getComputedStyle($("n"), "::before").content + " o" + px(getComputedStyle($("o")).gridTemplateColumns) +
	" s" + w($("s").shadowRoot.querySelector("p"));
</script>`

// The widths wanted are Chrome's for the same page and font.
func TestFontUnits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/g.ttf" {
			w.Header().Set("Content-Type", "font/ttf")
			w.Write(goregular.TTF)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, fontUnitPage)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(context.Background(), srv.URL, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Until the font is here, the widths are those of the font used instead.
	if got, err := p.EvalConsole(`document.body.offsetWidth + " " + (w($("a")) == 111)`); err != nil || got != `"800 false"` {
		t.Errorf("before the font: %v, %v", got, err)
	}
	if err := p.Runtime.Settle(t.Context(), 50*time.Millisecond, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, q := range [][2]string{
		{`all()`, `a111 b122 c106 d144.5 e40 f60 g60 h123.5 i60 j46 k1 l89 m21 q111 k22,11 n33.5\"2ch\" o33.5 s55.5`},
		{`(document.documentElement.style.lineHeight = "40px", $("a").style.fontSize = "10px", w($("g")) + " " + w($("a")))`, `80 55.5`},
	} {
		if got, err := p.EvalConsole(q[0]); err != nil || got != `"`+q[1]+`"` {
			t.Errorf("%s =\n%v, %v; want\n%s", q[0], got, err, q[1])
		}
	}
}
