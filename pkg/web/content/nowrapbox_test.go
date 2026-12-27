package content

import "testing"

// Where lines break beside a box in an element with white-space: nowrap (# is a box), as
// measured in Chromium 162.
func TestBreaksByNowrapBoxes(t *testing.T) {
	p := pressPage(t, `<style>.t { width: 1px; font: 16px/20px Arial } i { display: inline-block; width: 10px; height: 10px } .n { white-space: nowrap } .p { padding: 0 2px } .w { white-space: normal }</style>`)
	eval(t, p, `lines = h => { const d = document.createElement("div"); d.className = "t"; d.innerHTML = h.replaceAll("#", "<i></i>").replaceAll("<n>", "<span class=n>").replaceAll("<p>", "<span class='n p'>"); document.body.append(d); return d.offsetHeight / 20 }; 1`)
	for html, want := range map[string]string{
		"aa#bb": "3", "<n>#</span>bb": "2", "<n>#</span><span>bb</span>": "2", "<p>#</span>bb": "2",
		"<n>#bb</span>cc": "1", "<n>aa#</span>cc": "2", "aa<n>#</span>cc": "3", "aa<p>#</span>cc": "3",
		"<n>#<span class=w>bb</span></span>": "1", "<n>#</span>#": "2", "<n>#</span><n>#</span>": "2", "<n>##</span>": "1",
		"<n>#</span>,bb": "1", "(<n>#</span>bb": "3", "<n>aa</span>bb": "1",
	} {
		if got := eval(t, p, `lines("`+html+`")`); got != want {
			t.Errorf("%s: %s lines, not %s", html, got, want)
		}
	}
}
