package content

import (
	"context"
	"testing"

	"godeep/pkg/web/fetch"
)

// Links tell scripts when their stylesheet is there, whether a script added
// them or the document had them.
func TestLinkEvents(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://links.test/", `<!doctype html>
<link rel=stylesheet href="data:text/css,p{width:50px}" onload="log.push('page')">
<link rel=stylesheet media=print href="data:text/css,p{height:70px}" onload="this.media='all';log.push('print')">
<p id=p>x</p><script>
var log=[];
function add(name, rel, href, as) {
	const l = document.createElement("link");
	l.addEventListener("load", () => log.push(name + " " + !!l.sheet));
	l.addEventListener("error", () => log.push(name + " failed"));
	l.href = href; l.rel = rel; if (as) l.as = as;
	document.head.appendChild(l);
}
add("sheet", "stylesheet", "data:text/css,p{margin-left:30px}");
add("preload", "preload", "data:text/css,p{margin-left:90px}", "style");
const late = document.createElement("link");
late.onload = () => { log.push("late " + late.rel); late.rel = "stylesheet"; late.href = late.getAttribute("href"); };
document.head.appendChild(late);
late.rel = "preload"; late.as = "style"; late.href = "data:text/css,p{padding-left:5px}";
add("broken", "stylesheet", "data:nothing");
log.push("script");
</script>`, Options{Fetcher: fetch.New(), ViewportWidth: 400, ViewportHeight: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(400, nil)
	got, err := p.EvalConsole(`(r => log[0] + ";" + log.slice(1).sort().join() + ";" + [r.left - 8, r.width, r.height, log.length])(document.getElementById("p").getBoundingClientRect())`)
	if err != nil {
		t.Fatal(err)
	}
	if want := `script;broken failed,late preload,late stylesheet,page,preload false,print,sheet true;30,55,70,8`; got != want && got != `"`+want+`"` {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
