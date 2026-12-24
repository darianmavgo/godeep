package content

import "testing"

// What the attributes of old pages say of how they look. The numbers are
// Chromium's.
func TestOldAttributes(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>div.b{width:100px;height:10px}</style><body text="#333366" link=green bgcolor=ivory leftmargin=0 topmargin=0>
<font id=f color=ff0000 size=5 face=Courier>x</font><a id=a href=/x>link</a>
<center id=c><div class=b id=b1></div><table id=t><tr><td id=td nowrap>x</table></center><div align=right><div class=b id=b2></div></div>
<ol type=a id=ol><li id=l1>one<li type=I id=l2>two</ol><p id=j style="width:200px;text-align:justify">Some words that need more than one line to stand on <span id=e>it</span></p>`)
	p.LayoutBox(800, nil)
	evals(t, p, [][2]string{
		{`((s) => [s.color, s.fontSize, s.fontFamily])(getComputedStyle(f)).join()`, `rgb(255, 0, 0),24px,courier`},
		{`getComputedStyle(a).color + getComputedStyle(document.body).color + getComputedStyle(document.body).backgroundColor`, "rgb(0, 128, 0)rgb(51, 51, 102)rgb(255, 255, 240)"},
		{`[c, t, b2.parentNode, j].map((n) => getComputedStyle(n).textAlign).join()`, "-webkit-center,start,-webkit-right,justify"},
		{`[b1, b2].map((n) => n.getBoundingClientRect().x).join() + getComputedStyle(td).whiteSpace`, "350,700nowrap"},
		{`Math.round(t.getBoundingClientRect().x + t.offsetWidth / 2) + ""`, "400"},
		{`[ol, l1, l2].map((n) => getComputedStyle(n).listStyleType).join()`, "lower-alpha,lower-alpha,upper-roman"},
		{`f.color = "blue"; f.size = "1"; getComputedStyle(f).color + getComputedStyle(f).fontSize`, "rgb(0, 0, 255)10px"},
	})
}
