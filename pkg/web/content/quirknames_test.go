package content

import (
	"strings"
	"testing"
)

// In quirks mode selectors find ids and classes without regard to capital letters, but
// getElementById, classList and [class] don't. The answers are Chromium 162's.
func TestNamesInQuirksMode(t *testing.T) {
	const page = `<style>.Foo{color:rgb(1,0,0)}#Bar{color:rgb(2,0,0)}.a .BELOW{color:rgb(3,0,0)}div:not(.NOT){z-index:4}:is(.IS,#none){color:rgb(5,0,0)}.has:has(.INNER){color:rgb(6,0,0)}[class="Attr"]{color:rgb(7,0,0)}.LATE{color:rgb(8,0,0)}.up.LATER p{color:rgb(9,0,0)}.\C9 t{color:rgb(10,0,0)}</style><div id=t1 class=foo>x</div><div id=bar>x</div><div class=A><p id=t3 class=below>x</p></div><div id=t4 class=not>x</div><div id=t5 class=Is>x</div><div id=t6 class=HAS><i class=inner>x</i></div><div id=t7 class=attr>x</div><div id=t8>x</div><div id=t9 class=Up><p id=t10>x</p></div><div id=t11 class="ét">x</div><div id=host></div><pre id=out></pre><script>const o=[],c=e=>getComputedStyle(e).color,g=i=>document.getElementById(i);o.push(c(g("t1")),c(g("bar")),c(g("t3")),getComputedStyle(g("t4")).zIndex,c(g("t5")),c(g("t6")),c(g("t7")));o.push(c(g("t8")));g("t8").className="late";o.push(c(g("t8")));o.push(c(g("t10")));g("t9").className="UP later";o.push(c(g("t10")));g("t9").className="UP LATER";o.push(c(g("t10")));o.push(c(g("t11")));o.push(document.querySelectorAll(".FOO").length,!!document.querySelector("#BAR"),!!g("BAR"),g("t1").matches(".fOO"),!!g("t3").closest(".a"),document.getElementsByClassName("FOO").length,g("t9").getElementsByClassName("x").length,document.querySelector(".Foo")&&document.querySelector(".Foo").id,g("t1").classList.contains("FOO"));const r=g("host").attachShadow({mode:"open"});r.innerHTML="<style>.In{color:rgb(11,0,0)}</style><b class=iN>x</b>";o.push(c(r.querySelector("b")),!!r.querySelector(".IN"));g("out").textContent = JSON.stringify(o)</script>`
	for start, want := range map[string]string{
		"":                `["rgb(1, 0, 0)","rgb(2, 0, 0)","rgb(3, 0, 0)","auto","rgb(5, 0, 0)","rgb(6, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(8, 0, 0)","rgb(0, 0, 0)","rgb(9, 0, 0)","rgb(9, 0, 0)","rgb(0, 0, 0)",1,true,false,true,true,1,0,"t1",false,"rgb(11, 0, 0)",true]`,
		"<!doctype html>": `["rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","4","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)","rgb(0, 0, 0)",0,false,false,false,false,0,0,null,false,"rgb(0, 0, 0)",false]`,
	} {
		p, err := LoadHTML(t.Context(), "https://a.test/", start+page, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ReplaceAll(saidIn(t, p, ""), `\"`, `"`); got != want {
			t.Errorf("%q: got\n%s\nwant\n%s", start, got, want)
		}
		p.Close()
	}
}
