package devtools

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Which scripts run with an integrity, from here and from elsewhere, and in what order
// the types of the window's listeners are listed.
func TestRefusedScripts(t *testing.T) {
	js := `window.ran = 1`
	sum := sha256.Sum256([]byte(js))
	like(t, "refused", map[string]string{"/a.js": js, "/": `<!DOCTYPE html><body><script>
const other = location.origin.replace("127.0.0.1", "localhost"), right = "sha256-` + base64.StdEncoding.EncodeToString(sum[:]) + `";
window.res = [];
let i = 0;
for (const type of ["", "module"]) for (const from of ["same", "other"]) for (const cross of [null, "anonymous"]) for (const [k, v] of Object.entries({none: "", right, wrong: right.replace(/-..../, "-AAAA"), junk: "junk"})) {
	const s = document.createElement("script");
	s.type = type;
	if (cross) s.crossOrigin = cross;
	s.integrity = v;
	s.src = (from === "same" ? "" : other) + "/a.js?" + i++;
	const n = [type || "classic", from, cross, k].join(" ");
	s.onload = () => res.push(n + ": ran");
	s.onerror = () => res.push(n + ": refused");
	document.body.append(s);
}</script>`},
		`run setTimeout(() => {}, 1500)`,
		`Runtime.evaluate {"expression":"res.sort()", "returnByValue":true}`,
	)
}

func TestWindowListeners(t *testing.T) {
	like(t, "windowlisteners", map[string]string{"/": `<!DOCTYPE html><body><script>
window.said = [];
const add = EventTarget.prototype.addEventListener;
EventTarget.prototype.addEventListener = function (type, ...a) { said.push(type); return add.call(this, type, ...a); };
const f = () => {};
addEventListener("visibilitychange", f, true);
window.addEventListener("keydown", f);
addEventListener("click", f);
addEventListener("pageshow", f);
addEventListener("load", f);
removeEventListener("keydown", f);
addEventListener("keydown", f, {once: true});
EventTarget.prototype.addEventListener = add;
</script>`},
		`Runtime.evaluate {"expression":"[said, addEventListener === document.addEventListener, Object.hasOwn(window, 'addEventListener'), Object.hasOwn(Window.prototype, 'addEventListener')].join()"}`,
		`LISTENERS window`,
	)
}

// Listeners are those of the world that the object is of, unless all are asked for.
func TestListenersOfWorlds(t *testing.T) {
	like(t, "worldlisteners", map[string]string{"/": `<!DOCTYPE html><body><p id=p>text</p><script>addEventListener("click", function own() {}); p.onclick = function mine() {}</script>`},
		`Page.enable {}`,
		`Page.addScriptToEvaluateOnNewDocument {"source": "\naddEventListener('pageshow', function apart(e) {}, true); document.addEventListener('keydown', {handleEvent: function given() {}}); (function () { p.addEventListener('focus', function inside() {}) })()", "worldName": "tools", "runImmediately": true}`,
		`LISTENERS window`,
		`LISTENERS document`,
		`LISTENERS p`,
		`LISTENERS document {"depth": -1}`,
		`LISTENERS document {"depth": -1, "pierce": true}`,
	)
}

// The scripts that another client has in a world of its own aren't the page's either.
func TestListenersOfOthers(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><script>addEventListener("click", () => {}); addEventListener("focus", Date); addEventListener("blur", (() => {}).bind(1))</script>`}))
	other, c := newTalker(t, b), newTalker(t, b)
	other.ask("Page.enable", "{}")
	other.ask("Page.addScriptToEvaluateOnNewDocument", `{"source": "addEventListener('pageshow', () => {})", "worldName": "tools", "runImmediately": true}`)
	var o struct{ Result struct{ ObjectID string } }
	if err := json.Unmarshal([]byte(c.ask("Runtime.evaluate", `{"expression": "window"}`)), &o); err != nil {
		t.Fatal(err)
	}
	got := c.ask("DOMDebugger.getEventListeners", fmt.Sprintf(`{"objectId": %q}`, o.Result.ObjectID))
	if strings.Contains(got, "pageshow") || strings.Count(got, `"type"`) != 3 {
		t.Error(got)
	}
}
