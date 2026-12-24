package content

import "testing"

// The last thing that a script sets on an element's style wins, as in Chromium.
func TestInlineStyleOrder(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><body><script>
const t = (...s) => { const e = document.createElement("p"); document.body.append(e);
  for (const x of s) { const [k, v] = x.split("="); if (k === "cssText") e.style.cssText = v; else e.style[k] = v; }
  const c = getComputedStyle(e); return [c.marginTop, c.fontFamily, c.borderTopWidth, c.flexGrow, c.overflowX].join(" "); };
</script>`}, nil)
	for _, c := range [][2]string{
		{`t("margin=1px","marginTop=2px","margin=3px")`, `3px "Times New Roman" 0px 0 visible`},
		{`t("marginTop=2px","margin=3px","marginTop=4px")`, `4px "Times New Roman" 0px 0 visible`},
		{`t("fontFamily=a","font=12px b","fontFamily=c")`, `12px c 0px 0 visible`},
		{`t("border=1px solid","borderWidth=2px","border=3px solid")`, `16px "Times New Roman" 3px 0 visible`},
		{`t("flex=1","flexGrow=2","flex=3")`, `16px "Times New Roman" 0px 3 visible`},
		{`t("cssText=margin-top:1px;margin:2px","margin=")`, `16px "Times New Roman" 0px 0 visible`},
	} {
		if got := eval(t, p, c[0]); got != c[1] {
			t.Errorf("%s:\n got %s\nwant %s", c[0], got, c[1])
		}
	}
}
