package gomiumgio

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"github.com/coder/websocket"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"image"
)

const besidePage = `<!doctype html><html lang=en><head><title>Beside</title><link rel=stylesheet href=/site.css>
<style>
#card::before { content: "Note: "; color: teal }
@media (min-width: 100px) { .card { padding: 12px 1em } }
</style></head>
<body class="home dark"><!-- the start --><header><h1>Heading</h1></header>
<main><div id=card class="card wide" style="color: var(--ink); margin: 4px" data-n=1><p>Some <b>bold</b> text</p><img src=/none.png alt=None></div>
<ul><li>One<li>Two<li>Three</ul><input value=typed><svg width=20 height=20><circle r=8 cx=10 cy=10 /></svg></main>
<script src=/site.js></script></body></html>`

const besideCSS = `:root { --ink: #333; --gap: 8px }
body { font: 14px/1.5 Arial, sans-serif; margin: 0; background: #fff }
.card { border: 1px solid rgb(200 0 0 / 50%); border-radius: 4px; display: flex; gap: var(--gap); color: red; widht: 3px }
.card:hover { background: yellow }
div.card.wide { width: calc(100% - 40px); transition: color .3s ease-in-out }
h1 { font-size: 2em }
`

const besideJS = `console.log("text", 1, true, null, undefined);
console.log({a: 1, b: {c: [1, 2, 3]}, f() {}}, [1, "two", {three: 3}]);
console.info("info %s and %c styled", "arg", "color: red");
console.warn("a warning");
function deep() { console.error("an error", new Error("made")); }
deep();
console.table([{x: 1, y: 2}, {x: 3, y: 4}]);
console.group("group"); console.log("inside"); console.groupEnd();
console.log("again"); console.log("again");
console.count(); console.assert(1 === 2, "not so");
console.log(document.body, document.querySelectorAll("li"), new Map([["k", 1]]), Symbol("s"), 12n, /re/g, () => 1, class A {});
setTimeout(() => { throw new TypeError("uncaught") }, 0);
Promise.reject(new Error("refused"));
`

// besidePages are the pages to compare with, and which element to select there.
type besideCase struct {
	name, pick string
	files      map[string]string
	steps      []besideStep // others than besideSteps
}

type besideStep struct{ name, script string }

var besidePages = []besideCase{
	{name: "passkeys", files: map[string]string{"/": `<!doctype html><title>Passkeys</title><p>Keys<script>
const bytes = (n) => new Uint8Array(n).fill(7); let last;
const make = (name, o) => navigator.credentials.create({ publicKey: { challenge: bytes(16), rp: { name: "x" }, user: { id: bytes(5), name, displayName: name },
	pubKeyCredParams: [{ type: "public-key", alg: -7 }], timeout: 1000, ...o } }).then((c) => { last = c.rawId; return "made"; }, String);
const ask = () => navigator.credentials.get({ publicKey: { challenge: bytes(16), timeout: 1000, allowCredentials: [{ type: "public-key", id: last }] } }).then((c) => "signed", String);
</script>`}, steps: []besideStep{
		{"start", `await views.showView("webauthn-pane");`},
		{"enabled", `press("Enable virtual authenticator environment");`},
		{"options", `const p = find((e) => e.id === "protocol"); p.value = "u2f"; p.dispatchEvent(new Event("change")); await rest();`},
		{"added", `const p = find((e) => e.id === "protocol"); p.value = "ctap2"; p.dispatchEvent(new Event("change")); await rest();

press("Supports resident keys"); await rest(); press("Supports user verification"); await rest(); press("Supports large blob"); await rest(); press("Add"); await rest();`},
		{"second", `press("Add"); await rest();`},
		{"no-key", `say(await inPage("make('ann')"));`},
		{"active", `find((e) => e.type === "radio").click(); await rest(); say(await inPage("make('ann', { authenticatorSelection: { residentKey: 'required' } })")); say(await inPage("make('bob')")); await rest();`},
		{"signed", `say(await inPage("ask()")); say(await inPage("ask()")); await rest();`},
		{"removed", `find((e) => e.localName === "devtools-button" && e.textContent.trim() === "Remove").click(); await rest();`},
		{"renamed", `find((e) => e.title === "Edit name").click(); await rest(); const f = find((e) => e.className === "authenticator-name-field"); f.value = "My key"; f.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })); await rest();`},
		{"one-less", `find((e) => e.localName === "button" && e.className === "text-button").click(); await rest(); say(await inPage("make('cid')")); await rest();`},
		{"reloaded", `SDK.TargetManager.TargetManager.instance().primaryPageTarget().model(SDK.ResourceTreeModel.ResourceTreeModel).reloadPage(); await new Promise((r) => setTimeout(r, 1500)); say(await inPage("make('dan')")); await rest();`},
		{"disabled", `press("Enable virtual authenticator environment"); await rest();`},
	}},
	{name: "autofill", files: map[string]string{"/": `<!doctype html><title>Autofill</title><form><p><label>Name <input name=name autocomplete=name></label><p><label>Street <input name=street autocomplete=street-address></label>
<p><label>City <input name=city></label><p><label>Zip code <input name=zip></label><p><label>Country <select name=country><option>Germany<option>United States</select></label><p><label>E-mail <input id=mail></label></form>`, "/other": "<p>Other"}, steps: []besideStep{
		{"start", `await views.showView("autofill-view");`},
		{"tests", `press("Show test addresses in autofill menu"); await rest();`},
		{"filled", `const n = await node("input"); await views.showView("console");
for (let i = 0; i < 30; i++) { const a = await n.domModel().target().model(SDK.AutofillModel.AutofillModel).agent.invoke_trigger({ fieldId: n.backendNodeId(), address: { fields: [["ADDRESS_HOME_COUNTRY", "US"], ["NAME_FULL", "Jon Stewart Doe"],
	["ADDRESS_HOME_LINE1", "1600 Fake Street"], ["ADDRESS_HOME_LINE2", "Apartment 1"], ["ADDRESS_HOME_ZIP", "94043"], ["ADDRESS_HOME_CITY", "Mountain View"], ["ADDRESS_HOME_STATE", "CA"], ["EMAIL_ADDRESS", "test@example.us"]].map(([name, value]) => ({ name, value })) } });
	if (!a.getError()) break; await rest(); }
await rest();`},
		{"marked", `find((e) => e.className.includes?.("matches-filled-field")).dispatchEvent(new MouseEvent("mouseenter")); await rest();`},
		{"unmarked", `find((e) => e.className.includes?.("matches-filled-field")).dispatchEvent(new MouseEvent("mouseleave")); await rest();`},
		{"away", `await inPage("location = '/other'"); await new Promise((r) => setTimeout(r, 1500));`},
	}},
	{name: "plain", pick: "#card", files: map[string]string{"/": besidePage, "/site.css": besideCSS, "/site.js": besideJS}},
	{name: "frames", pick: "iframe", files: map[string]string{
		"/":     `<!doctype html><title>Frames</title><script src=/site.js></script><iframe id=one name=first src=/in></iframe><iframe srcdoc="<b>Text</b><script>console.log('in srcdoc')</script>"></iframe><iframe></iframe><p>Below`,
		"/in":   `<!doctype html><title>Inside</title><link rel=stylesheet href=/in.css><h2 class=t>Inside</h2><script>console.log("inside", location.pathname, top === parent); setTimeout(() => nothing.here, 0)</script><iframe src=/deep></iframe>`,
		"/deep": "<p>Deep", "/in.css": ".t { color: green }", "/site.js": "console.log('top')",
	}},
	{name: "form", pick: "form", files: map[string]string{
		"/": `<!doctype html><title>Form</title><style>form { display: grid; grid-template-columns: 8em 1fr; gap: 6px } input:invalid { outline: 1px solid red } @layer base { label { font-weight: bold } }</style>
<form action=/send method=post><label for=a>Name</label><input id=a name=a required placeholder="Your name"><label for=b>Mail</label><input id=b type=email value=wrong><label>Pick</label><select name=c><option>One<option selected>Two</select><label for=nobody>Off</label><input type=checkbox checked disabled><textarea rows=2>Text</textarea><button>Send</button></form><script src=/site.js></script>`,
		"/site.js": `const f = document.forms[0];
f.addEventListener("submit", (e) => e.preventDefault());
f.a.onfocus = function focused() {};
window.addEventListener("scroll", () => {}, {passive: true});
console.log(f, f.elements, new FormData(f), f.checkValidity());
fetch("/api").then(r => r.json()).catch(e => console.error(e));
document.querySelector("..");`,
	}},
	{name: "led", pick: "p", files: map[string]string{ // a reload leads elsewhere, in the page and in a frame
		"/":     "<!doctype html><title>Led</title><p>First<script>function lead() { location = '/two'; }\nif (performance.getEntriesByType('navigation')[0].type === 'reload') setTimeout(lead, 100)</script>",
		"/two":  "<!doctype html><title>Two</title><p>Second<iframe src=/in></iframe>",
		"/in":   "<!doctype html><script>function go() { fetch('/data'); location = '/end'; }\nsetTimeout(go, 100)</script>",
		"/data": "{}", "/end": "<p>End",
	}},
	{name: "long", pick: "#r150", files: map[string]string{
		"/": "<!doctype html><title>Long</title><style>table { border-collapse: collapse } td { border: 1px solid #ccc; padding: 2px 6px } tr:nth-child(odd) { background: #eee }</style><table>" + besideRows() + "</table><script>for (let i = 0; i < 300; i++) console.log('line ' + i, i)</script>",
	}},
}

func besideRows() string {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "<tr id=r%d><td>%d<td class=\"cell c%d\">Row %d<td><a href=/%d>link</a>", i, i, i%7, i, i)
	}
	return b.String()
}

// besideSteps are run in the tools themselves, Gomium's and Chromium's.
var besideSteps = []besideStep{
	{"elements", `const n = await node(PICK); await Common.Revealer.reveal(n);`},
	{"computed", `await views.showView("computed");`},
	{"layout", `await views.showView("elements.layout");`},
	{"listeners", `await views.showView("elements.event-listeners");`},
	{"dom-properties", `await views.showView("elements.dom-properties");`},
	{"accessibility", `await views.showView("accessibility.view");`},
	{"console", `await views.showView("console");`},
	{"sources", `await views.showView("sources"); const Workspace = await import("./models/workspace/workspace.js"); const u = Workspace.Workspace.WorkspaceImpl.instance().uiSourceCodes().find(u => u.url().endsWith("site.js")); if (u) await Common.Revealer.reveal(u);`},
	{"requests", `await views.showView("network"); SDK.TargetManager.TargetManager.instance().primaryPageTarget().model(SDK.ResourceTreeModel.ResourceTreeModel).reloadPage(); await new Promise((r) => setTimeout(r, 4000));`},
	{"headers", besideTab("headers-component")},
	{"response", besideTab("response")},
	{"initiator", besideTab("initiator")},
	{"timing", besideTab("timing")},
}

// besideTab shows a tab of the last request that a page's own file is for.
func besideTab(tab string) string {
	return `const Logs = await import("./models/logs/logs.js"), Forward = await import("./panels/network/forward/forward.js");
const l = Logs.NetworkLog.NetworkLog.instance().requests().filter((r) => !r.url().endsWith("/favicon.ico"));
await Common.Revealer.reveal(Forward.UIRequestLocation.UIRequestLocation.tab(l.at(-1), "` + tab + `"));`
}

func besideScript(step string) string {
	return `(async () => { globalThis.besideErrors ??= (addEventListener("error", (e) => besideErrors.push(e.error?.stack)), []); const say = (t) => { (globalThis.besideSaid ??= []).push(t); }; try {
const Common = await import("devtools://devtools/bundled/core/common/common.js"), SDK = await import("devtools://devtools/bundled/core/sdk/sdk.js"), UI = await import("devtools://devtools/bundled/ui/legacy/legacy.js");
const views = UI.ViewManager.ViewManager.instance();
const every = function* (at) { for (const e of at.querySelectorAll("*")) { yield e; if (e.shadowRoot) yield* every(e.shadowRoot); } };
const find = (is) => { for (const e of every(document)) if (is(e)) return e; throw new Error("nothing like " + is); };
const press = (text) => find((e) => (e.localName === "devtools-checkbox" || e.localName === "devtools-button") && e.textContent.trim() === text).click();
const rest = () => new Promise((r) => setTimeout(r, 400));
const inPage = async (expression) => { await SDK.TargetManager.TargetManager.instance().primaryPageTarget().emulationAgent().invoke_setFocusEmulationEnabled({ enabled: true }); await SDK.TargetManager.TargetManager.instance().primaryPageTarget().pageAgent().invoke_bringToFront(); const a = await SDK.TargetManager.TargetManager.instance().primaryPageTarget().runtimeAgent().invoke_evaluate({ expression, awaitPromise: true, userGesture: true }); return a.result.value ?? a.result.description; };
const node = async (q) => { const m = SDK.TargetManager.TargetManager.instance().primaryPageTarget().model(SDK.DOMModel.DOMModel); const d = await m.requestDocument(); return m.nodeForId(await m.querySelector(d.id, q)); };
` + strings.ReplaceAll(step, `import("./`, `import("devtools://devtools/bundled/`) + `
say("done"); } catch (e) { say("FAILED " + e + e.stack) } })(); 0`
}

// TestToolsBeside shows the same page in the developer tools of Gomium and, with their
// frontend in a tab, of the Chromium that DEVTOOLS_CHROMIUM names, and writes what both
// say and look like to GOMIUM_SHOTS, to compare by eye. A page takes two minutes: run one
// with -run TestToolsBeside/form. TestToolsBeside/saved is for a real page: GOMIUM_SAVED is
// the folder with its files, index.html first, whose addresses must all be local ones, and
// GOMIUM_SAVED_PICK the selector of the element to look at.
func TestToolsBeside(t *testing.T) {
	dir, chromium := os.Getenv("GOMIUM_SHOTS"), os.Getenv("DEVTOOLS_CHROMIUM")
	if dir == "" || chromium == "" {
		t.Skip("DEVTOOLS_CHROMIUM or GOMIUM_SHOTS isn't set")
	}
	if saved := os.Getenv("GOMIUM_SAVED"); saved != "" {
		t.Run("saved", func(t *testing.T) {
			files := map[string]string{}
			err := filepath.WalkDir(saved, func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := os.ReadFile(name)
				at, _ := filepath.Rel(saved, name)
				files[strings.TrimSuffix("/"+filepath.ToSlash(at), "index.html")] = string(b)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			beside(t, filepath.Join(dir, "saved-"), chromium, besideCase{pick: cmp.Or(os.Getenv("GOMIUM_SAVED_PICK"), "body"), files: files})
		})
	}
	for _, p := range besidePages {
		t.Run(p.name, func(t *testing.T) { beside(t, filepath.Join(dir, p.name+"-"), chromium, p) })
	}
}

// host is a name for the page's server: passkeys are only for named ones.
func (p besideCase) host() string {
	if p.name == "passkeys" {
		return "localhost"
	}
	return "127.0.0.1"
}

func beside(t *testing.T, to, chromium string, page besideCase) {
	pick, files, steps := page.pick, page.files, page.steps
	if steps == nil {
		steps = besideSteps
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", savedType(r.URL.Path))
		_, _ = io.WriteString(w, text)
	}))
	defer srv.Close()
	srv.URL = strings.Replace(srv.URL, "127.0.0.1", page.host(), 1)
	write := func(name string, b []byte) {
		if err := os.WriteFile(to+name, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := func(s string) []byte {
		return []byte(strings.NewReplacer(srv.URL, "SITE", strings.TrimPrefix(srv.URL, "http://"), "HOST", "|", "\n").Replace(s) + "\n")
	}

	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.toolsAt(srv.URL + "/")
	own := r.win.tab().tools.tab
	// While a script takes long, the page is another goroutine's: ours has to have it back first.
	theirs := func() *content.Page {
		if !own.takeBack(20 * time.Second) {
			t.Fatal("the tools' own page is busy")
		}
		return own.WebPage()
	}
	for i, s := range steps {
		if _, _, err := theirs().Runtime.EvalText(besideScript(strings.Replace(s.script, "PICK", strconv.Quote(pick), 1)), "beside"); err != nil {
			t.Fatal(err)
		}
		said := ""
		for end, more := time.Now().Add(20*time.Second), 0; time.Now().Before(end) && more < 700; time.Sleep(2 * time.Millisecond) {
			r.frame(16*time.Millisecond, r.win.Frame)
			if more == 0 {
				said, _, _ = theirs().Runtime.EvalText("String(globalThis.besideSaid)", "beside")
			}
			if strings.Count(said, "done")+strings.Count(said, "FAILED") > i { // what it shows comes a little later
				more++
			}
		}
		if page.steps != nil {
			t.Logf("%s: %s", s.name, said)
		}
		if strings.Contains(said, "FAILED") || strings.Count(said, "done") != i+1 {
			t.Errorf("%s: %s", s.name, said)
			for _, m := range theirs().ConsoleSnapshot() {
				if m.Level == "error" && i <= 1 {
					t.Log(m.Text)
				}
			}
		}
		text, _, err := theirs().Runtime.EvalText(toolsText, "beside")
		if err != nil {
			t.Fatal(err)
		}
		write(s.name+"-gomium.txt", lines(text))
		var b bytes.Buffer
		if err := png.Encode(&b, shot(t, r.win, "beside", image.Pt(1264, 892))); err != nil {
			t.Fatal(err)
		}
		write(s.name+"-gomium.png", b.Bytes())
	}
	if at, _ := theirs().EvalConsole("besideErrors[0]"); at != "undefined" {
		t.Log(at)
	}
	var size image.Point
	at, _ := theirs().EvalConsole("innerWidth + ' ' + innerHeight")
	if n, _ := fmt.Sscan(strings.Trim(at, "\"'"), &size.X, &size.Y); n != 2 {
		t.Fatal(at)
	}
	size.X -= int(r.win.tab().tools.bounds.X + r.win.tab().tools.bounds.Width) // the tools draw the page's place too
	for _, m := range theirs().Console {
		if m.Level == "error" {
			t.Log(m.Text)
		}
	}

	cmd := exec.Command(chromium, "--headless=new", "--mute-audio", "--no-first-run", "--window-size=1264,892", "--remote-debugging-port=0", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE localhost", "--remote-allow-origins=*", "--user-data-dir="+t.TempDir(), srv.URL+"/")
	user := strings.TrimPrefix(cmd.Args[len(cmd.Args)-2], "--user-data-dir=")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var c *websocket.Conn
	id := 0
	do := func(method string, params any) json.RawMessage {
		id++
		p, _ := json.Marshal(params)
		if err := c.Write(context.Background(), websocket.MessageText, fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, id, method, p)); err != nil {
			t.Fatal(err)
		}
		for {
			_, b, err := c.Read(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				ID     int
				Result json.RawMessage
			}
			if _ = json.Unmarshal(b, &m); m.ID == id {
				return m.Result
			}
		}
	}
	defer func() {
		if c != nil {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"id":99999,"method":"Browser.close"}`))
		}
		time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		time.Sleep(300 * time.Millisecond)
	}()
	port := ""
	for end := time.Now().Add(60 * time.Second); port == ""; time.Sleep(300 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Chromium doesn't answer")
		}
		b, _ := os.ReadFile(filepath.Join(user, "DevToolsActivePort"))
		port, _, _ = strings.Cut(string(b), "\n")
		port = strings.TrimSpace(port)
	}
	type target struct {
		ID, Type, URL string
		Socket        string `json:"webSocketDebuggerUrl"`
	}
	ask := func(method, path string, to any) {
		q, _ := http.NewRequest(method, "http://127.0.0.1:"+port+path, nil)
		a, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Body.Close()
		b, _ := io.ReadAll(a.Body)
		if err := json.Unmarshal(b, to); err != nil {
			t.Fatalf("%s: %s", path, b)
		}
	}
	time.Sleep(2 * time.Second)
	var l []target
	ask("GET", "/json/list", &l)
	var tools target
	for _, one := range l {
		if one.URL == srv.URL+"/" {
			// The page is as large as beside our tools, as long as this connection lives.
			p, _, err := websocket.Dial(t.Context(), one.Socket, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer p.CloseNow()
			seen := r.win.tab().viewSize
			if err := p.Write(t.Context(), websocket.MessageText, fmt.Appendf(nil, `{"id":1,"method":"Emulation.setDeviceMetricsOverride","params":{"width":%d,"height":%d,"deviceScaleFactor":1,"mobile":false}}`, seen.X, seen.Y)); err != nil {
				t.Fatal(err)
			}
			ask("PUT", "/json/new?devtools://devtools/bundled/devtools_app.html?ws=127.0.0.1:"+port+"/devtools/page/"+one.ID, &tools)
		}
	}
	var err error
	if c, _, err = websocket.Dial(t.Context(), tools.Socket, nil); err != nil {
		t.Fatal(err, l)
	}
	c.SetReadLimit(1 << 28)
	do("Emulation.setDeviceMetricsOverride", map[string]any{"width": size.X, "height": size.Y, "deviceScaleFactor": 1, "mobile": false})
	time.Sleep(6 * time.Second)
	for i, s := range steps {
		do("Runtime.evaluate", map[string]any{"expression": besideScript(strings.Replace(s.script, "PICK", strconv.Quote(pick), 1))})
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			var said struct{ Result struct{ Value string } }
			_ = json.Unmarshal(do("Runtime.evaluate", map[string]any{"expression": "String(globalThis.besideSaid)"}), &said)
			if v := said.Result.Value; strings.Count(v, "done")+strings.Count(v, "FAILED") > i {
				if strings.Contains(v, "FAILED") || page.steps != nil {
					t.Logf("Chromium, %s: %s", s.name, v)
				}
				break
			}
		}
		do("Page.bringToFront", map[string]any{}) // a step may have shown the page, and a hidden one has no picture
		time.Sleep(2 * time.Second)
		if s.name == "requests" {
			time.Sleep(4 * time.Second)
		}
		var text struct{ Result struct{ Value string } }
		_ = json.Unmarshal(do("Runtime.evaluate", map[string]any{"expression": toolsText}), &text)
		write(s.name+"-chromium.txt", lines(text.Result.Value))
		var picture struct{ Data []byte }
		_ = json.Unmarshal(do("Page.captureScreenshot", map[string]any{}), &picture)
		write(s.name+"-chromium.png", picture.Data)
	}
}

// savedType is the kind of a file of a saved page.
func savedType(name string) string {
	return cmp.Or(map[string]string{".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript", ".json": "application/json", ".map": "application/json", ".svg": "image/svg+xml", ".jpg": "image/jpeg", ".ico": "image/x-icon", ".webm": "video/webm", ".wav": "audio/wav", ".png": "image/png", ".woff2": "font/woff2"}[filepath.Ext(name)], "text/html")
}
