package content

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

func scripted(t *testing.T, html string) *Page {
	t.Helper()
	p, err := LoadHTMLWithOptions(context.Background(), "https://mutation.test/", html, Options{Fetcher: fetch.New(), ViewportWidth: 1280, ViewportHeight: 800})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// Which observers hear of a change, in which order and with what. The records
// are Chrome's.
func TestMutationRecords(t *testing.T) {
	p := scripted(t, `<!doctype html><body><div id=r><p id=a class=x>one</p><p id=b>two</p></div><script>
const L=[],$=i=>document.getElementById(i),r=$("r"),a=$("a"),b=$("b");
const mk=name=>new MutationObserver(rs=>{for(const m of rs)L.push(name+" "+(m.target.id||m.target.data)+" "+(m.attributeName||m.type)+" "+m.oldValue+" +"+m.addedNodes.length+"-"+m.removedNodes.length)});
const A=mk("A"),B=mk("B"),C=mk("C"),D=mk("D"),E=mk("E");
A.observe(r,{childList:true});
B.observe(r,{subtree:true,attributes:true,attributeOldValue:true});
C.observe(document,{subtree:true,childList:true});
D.observe(a,{attributes:true,attributeFilter:["title"]});
E.observe(b,{characterDataOldValue:true,subtree:true});
a.title="t";a.classList.add("y");a.firstChild.data="uno";b.firstChild.data="dos";
const n=document.createElement("i");n.id="n";n.title="not in r yet";r.append(n);n.append("u");n.title="k";
B.disconnect();a.title="late";
</script>`)
	const want = "A r childList null +1-0; C r childList null +1-0; C n childList null +1-0; D a title null +0-0; D a title null +0-0; E dos characterData two +0-0"
	if got, err := p.EvalConsole(`L.join("; ")`); err != nil || strings.Trim(got, `"`) != want {
		t.Errorf("got  %v (%v)\nwant %s", got, err, want)
	}
}

// Work on elements that aren't in the page leaves its layout alone.
func TestDetachedChangesKeepLayout(t *testing.T) {
	p := scripted(t, `<!doctype html><body><div id=a style="width:50px">x</div>`)
	eval := func(src, want string) {
		t.Helper()
		if got, err := p.EvalConsole(src); err != nil || strings.Trim(got, `"`) != want {
			t.Errorf("%s = %v (%v), want %v", src, got, err, want)
		}
	}
	eval(`var a = document.getElementById("a"); a.offsetWidth`, "50")
	box := p.lastBox
	eval(`var d = document.createElement("div"), m = document.createElement("img");
d.append(m, "text"); d.className = "c"; d.innerHTML += "<b>b</b>"; m.src = ""; d.lastChild.remove(); d.offsetWidth + m.width`, "0")
	eval(`a.setAttribute("aria-label", "l"); a.dataset.k = "v"; a.setAttribute("style", "width:50px"); a.offsetWidth`, "50")
	if p.lastBox != box {
		t.Error("the page was laid out again")
	}
	eval(`a.append(d); d.style.width = "20px"; d.offsetWidth`, "20")
	eval(`d.remove(); d.offsetWidth`, "0")
	eval(`a.attachShadow({mode: "open"}).innerHTML = "<p style='height:30px;margin:0'>"; a.offsetHeight`, "30")
	eval(`a.shadowRoot.firstChild.style.height = "40px"; a.offsetHeight`, "40")
}
