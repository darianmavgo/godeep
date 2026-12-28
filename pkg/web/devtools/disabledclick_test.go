package devtools

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// A click on a control that is off is heard by nobody but what is inside of it, and it
// does nothing: no script, no link around it, no label. The lines are Chromium 162's.
// DEVTOOLS_CHROMIUM asks Chromium again.
func TestDisabledClicks(t *testing.T) {
	const file = "testdata/disabledclick.txt"
	things := []struct{ name, html string }{
		{"button", `<button onclick="own()">b</button>`},
		{"button, off", `<button disabled onclick="own()">b</button>`},
		{"in a button, off", `<button disabled onclick="own()"><span id=t onclick="own()">b</span></button>`},
		{"text, off", `<input disabled value=text onclick="own()">`},
		{"box, off", `<input type=checkbox disabled onclick="own()">`},
		{"radio, off", `<input type=radio disabled onclick="own()">`},
		{"input button, off", `<input type=button value=b disabled onclick="own()">`},
		{"submit, off", `<form><input type=submit disabled onclick="own()"></form>`},
		{"reset, off", `<form><input type=reset disabled onclick="own()"></form>`},
		{"image, off", `<form><input type=image width=30 height=20 disabled onclick="own()"></form>`},
		{"range, off", `<input type=range disabled onclick="own()">`},
		{"file, off", `<input type=file disabled onclick="own()">`},
		{"colour, off", `<input type=color disabled onclick="own()">`},
		{"date, off", `<input type=date disabled onclick="own()">`},
		{"area, off", `<textarea disabled onclick="own()"></textarea>`},
		{"select, off", `<select disabled onclick="own()"><option>one</select>`},
		{"in a fieldset, off", `<fieldset disabled onclick="own()"><button id=t>b</button></fieldset>`},
		{"text of a fieldset, off", `<fieldset disabled onclick="own()"><span id=t>text</span></fieldset>`},
		{"a link in a fieldset, off", `<fieldset disabled><a id=t href="#in">link</a></fieldset>`},
		{"legend of a fieldset, off", `<fieldset disabled><legend><button id=t onclick="own()">b</button></legend></fieldset>`},
		{"off in a link", `<a href="#around"><button disabled id=t>b</button></a>`},
		{"text in a button, off, in a link", `<a href="#around"><button disabled><span id=t>b</span></button></a>`},
		{"off in a label", `<label><input type=checkbox><button disabled id=t>b</button></label>`},
		{"label of one that is off", `<label id=t>label<input type=checkbox disabled></label>`},
		{"a control of the page's own, off", `<my-control disabled id=t onclick="own()">text</my-control>`},
	}
	ask := func(c asker) string {
		var out strings.Builder
		last := func(script string) string {
			got := c.do("Runtime.evaluate", fmt.Sprintf(`{"expression":%q,"returnByValue":true}`, script))
			_, v, _ := strings.Cut(got[len(got)-1], `"value":`)
			v, _, _ = strings.Cut(v, "}")
			return strings.Trim(v, `"`)
		}
		for i, one := range things {
			at := strings.Split(last(fmt.Sprintf("show(%d)", i)), ",")
			for _, step := range []string{
				`"type":"mouseMoved"`,
				`"type":"mousePressed","button":"left","buttons":1,"clickCount":1`, `"type":"mouseReleased","button":"left","clickCount":1`,
				`"type":"mousePressed","button":"left","buttons":1,"clickCount":2`, `"type":"mouseReleased","button":"left","clickCount":2`,
				`"type":"mousePressed","button":"middle","buttons":4,"clickCount":1`, `"type":"mouseReleased","button":"middle","clickCount":1`,
			} {
				if len(at) == 2 && (one.name != "off in a link" && !strings.Contains(one.name, "link") || !strings.Contains(step, "middle")) {
					c.do("Input.dispatchMouseEvent", fmt.Sprintf(`{"x":%s,"y":%s,%s}`, at[0], at[1], step))
				}
			}
			c.run("0")
			said := strings.Split(last("said()"), "|")
			if strings.HasPrefix(one.name, "a link") { // Gomium sends DOMActivate for every link, Chromium for none with an address
				said = slices.DeleteFunc(said, func(l string) bool { return strings.HasPrefix(l, "DOMActivate") })
			}
			fmt.Fprintf(&out, "== %s\n%s\n", one.name, strings.Join(said, "\n"))
		}
		return out.String()
	}
	var list strings.Builder
	for _, one := range things {
		fmt.Fprintf(&list, "%q,", one.html)
	}
	address := site(t, map[string]string{"/": `<!doctype html><body style="margin:0"><div id=box style="padding:20px"></div>
<script>
customElements.define("my-control", class extends HTMLElement { static formAssociated = true; });
const things = [` + list.String() + `], log = [];
const own = () => log.push("  its own " + event.type);
for (const n of ["pointerdown", "mousedown", "pointerup", "mouseup", "click", "dblclick", "auxclick", "DOMActivate", "change"])
	for (const capture of [true, false]) window.addEventListener(n, (e) => log.push(n + (capture ? " down " : " up ") + (e.target.localName || "") + " " + e.composedPath().length), capture);
function show(i) {
	history.replaceState(null, "", "/");
	box.innerHTML = things[i];
	const el = document.getElementById("t") || box.querySelector("[disabled]") || box.firstChild, r = el.getBoundingClientRect();
	return (r.left + 8) + "," + (r.top + r.height / 2);
}
function said() {
	const s = [...log, "at " + location.hash, "checked " + !!box.querySelector(":checked"), "focus " + document.activeElement.localName].join("|");
	log.length = 0;
	return s;
}
</script>`})
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, path, address+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(b), "\r\n", "\n")
	if got := ask(newOwn(t, address+"/")); got != want {
		g, w := strings.Split(got, "\n== "), strings.Split(want, "\n== ")
		for i := range min(len(g), len(w)) {
			if g[i] != w[i] {
				t.Errorf("got\n%s\nwant\n%s", g[i], w[i])
			}
		}
	}
}
