package gomiumgio

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// recorderSite are the pages of TestRecorderUse. All that a click hits has a size of its own,
// whatever the fonts are, and each page writes down what it hears.
var recorderSite = map[string]string{
	"/said.js": `var bench = () => 0;
const said = (s) => { localStorage.did = (localStorage.did ?? "") + s + "\n"; };
const name = (n) => !n || n === document ? "document" : n === window ? "window" : n.id || n.textContent.trim().slice(0, 20) || n.localName;
for (const t of ["click", "dblclick", "auxclick", "contextmenu", "input", "change", "submit", "reset", "keydown", "keyup", "focusin"])
	addEventListener(t, (e) => { const n = e.composedPath()[0]; said([t, name(n), t[0] === "k" ? e.key + (e.shiftKey ? " shift" : "") + (e.ctrlKey ? " ctrl" : "") : /^(input|change)$/.test(t) ? (n.type === "checkbox" || n.type === "radio" ? n.checked : n.value ?? n.textContent) : "", e.isTrusted ? "" : "untrusted"].join(" ").trim()); }, true);
said("page " + document.title);`,
	"/form": `<!doctype html><meta charset=utf-8><title>Form</title>` + recorderStyle + `<form action=/sent>
<label for=name id=named>Full name</label><input id=name name=name autocomplete=off>
<input name=mail type=email aria-label="E-mail" class=mail>
<input name=secret type=password placeholder=Password>
<select name=size data-testid=size><option value=s>Small<option value=m>Medium<option value=l>Large</select>
<label><input type=checkbox name=news value=yes>Send me news</label>
<label><input type=radio name=way value=post>By post</label><label><input type=radio name=way value=mail checked>By mail</label>
<textarea name=text aria-label=Remarks></textarea>
<input type=number name=many value=3 aria-label="How many"><input type=range name=loud min=0 max=10 value=5 aria-label=Loudness>
<button type=reset class=again>Again</button><button name=go value=1><b>Send</b> it</button></form><script src=/said.js></script>`,
	"/sent": `<!doctype html><title>Sent</title>` + recorderStyle + `<h1 id=h>Thanks</h1><button id=ok>OK</button><script src=/said.js></script>`,
	"/menu": `<!doctype html><title>Menu</title>` + recorderStyle + `<style>[role=menu] { display: none; margin: 0; padding: 0 } .open [role=menu], li:hover > ul { display: block } li { list-style: none; width: 200px; height: 30px }</style>
<nav id=nav><button aria-haspopup=menu aria-expanded=false>File</button><ul role=menu><li role=menuitem tabindex=-1 data-qa=new>New</li><li role=menuitem tabindex=-1><span>Open</span> <kbd>Ctrl O</kbd></li><li role=menuitem tabindex=-1 class="last item">Open</li></ul></nav>
<details><summary>More</summary><button class=in>Within</button></details>
<button popovertarget=pop>Popover</button><div popover id=pop style="inset: 400px auto auto 20px; margin: 0"><button>In the popover</button></div>
<button id=ask>Ask</button><dialog id=dialog style="inset: 300px auto auto 300px; margin: 0"><form method=dialog><button value=yes>Yes</button><button value=no>No</button></form></dialog>
<x-box></x-box><svg width=100 height=40 role=img aria-label=Picture><rect width=100 height=40 fill=teal /></svg><p id=out></p>
<script src=/said.js></script><script>
const button = nav.querySelector("button");
button.onclick = () => button.setAttribute("aria-expanded", nav.classList.toggle("open"));
for (const li of nav.querySelectorAll("li")) li.onclick = () => { out.textContent = li.textContent; nav.classList.remove("open"); };
ask.onclick = () => dialog.showModal();
dialog.onclose = () => { said("answer " + dialog.returnValue); };
customElements.define("x-box", class extends HTMLElement { constructor() { super(); this.attachShadow({mode: "open"}).innerHTML = "<style>button { width: 100px; height: 30px }</style><button part=b>Deep <i>inside</i></button>"; } });
</script>`,
	"/links": `<!doctype html><title>Links</title>` + recorderStyle + `<a href=/two?a=1#part>To the second page</a><a href=#here id=jump>Jump</a><a href=/state id=state>In place</a><button id=late>Later</button><h2 id=here>Here</h2><p id=out></p>
<script src=/said.js></script><script>
state.onclick = (e) => { e.preventDefault(); history.pushState(1, "", "/state"); out.textContent = "in place"; document.title = "In place"; };
onpopstate = () => { said("popstate " + location.pathname); };
late.onclick = () => setTimeout(() => { location = "/two?late"; }, 1500);
</script>`,
	"/two": `<!doctype html><title>Second</title>` + recorderStyle + `<p>The second page</p><a href=/links>Back to the first</a><iframe src=/in title=Inside></iframe><script src=/said.js></script>`,
	"/in":  `<!doctype html><title>In</title>` + recorderStyle + `<button>In the frame</button><input aria-label=Framed><script src=/said.js></script>`,
	"/keys": `<!doctype html><title>Keys</title>` + recorderStyle + `<input id=search aria-label=Find><input id=other value=before><div id=edit contenteditable aria-label=Text></div><button id=press>Press</button>
<div role=listbox tabindex=0 id=list aria-label=List><div role=option>One</div><div role=option>Two</div></div><button id=after>After</button>
<script src=/said.js></script><script>list.onkeydown = (e) => { if (e.key.startsWith("Arrow")) e.preventDefault(); };
onkeydown = (e) => { if (e.key === "k" && e.ctrlKey) { e.preventDefault(); search.focus(); } };</script>`,
}

const recorderStyle = `<link rel=icon href="data:,"><style>body { margin: 10px } button, input, select, textarea, a, summary, label, [contenteditable], [role=listbox] { box-sizing: border-box; display: block; width: 200px; height: 30px; margin: 4px 0 } label input { display: inline-block; width: 20px; height: 20px; margin: 0 } iframe { width: 300px; height: 120px }</style>`

// recorderUse are the hands: they are the same in both browsers.
const recorderUse = `globalThis.rec = await (async () => {
const { SDK, UI, sleep, until, all, text, main, inPage, at } = use;
const Recorder = await at("panels/recorder/recorder.js"), Converters = await at("panels/recorder/converters/converters.js");
const panel = () => Recorder.RecorderPanel.RecorderPanel.instance();
const flow = () => panel().currentRecording?.flow;
const press = (what) => until(what, () => { const b = all("button, devtools-button").find((b) => (b.textContent.trim() === what || b.title === what) && !b.disabled); b?.click(); return !!b; });
const calm = async () => { for (let was = "", same = 0; same < 5; await sleep(100)) { const now = JSON.stringify(flow()); same = now === was ? same + 1 : 0; was = now; } };
const input = () => main().inputAgent();
const middle = async (what) => JSON.parse(await until(what, () => inPage("(() => { const q = (s, d = document) => d.querySelector(s); const n = " + what + "; if (!n || document.readyState !== 'complete') return ''; let r = n.getBoundingClientRect(), x = r.x + r.width / 2, y = r.y + r.height / 2; for (let w = n.ownerDocument.defaultView; w !== window; w = w.parent) { const f = w.frameElement.getBoundingClientRect(); x += f.x + w.frameElement.clientLeft; y += f.y + w.frameElement.clientTop; } return r.width ? JSON.stringify([x, y]) : ''; })()")));
const mouse = async (what, { button = "left", times = 1, dx = 0, dy = 0 } = {}) => {
	const [x, y] = await middle(what), of = { x: x + dx, y: y + dy, button };
	await input().invoke_dispatchMouseEvent({ type: "mouseMoved", x: of.x, y: of.y });
	for (let clickCount = 1; clickCount <= times; clickCount++) {
		await input().invoke_dispatchMouseEvent({ type: "mousePressed", ...of, buttons: button === "left" ? 1 : button === "right" ? 2 : 4, clickCount });
		await input().invoke_dispatchMouseEvent({ type: "mouseReleased", ...of, buttons: 0, clickCount });
	}
	await calm();
};
const codes = { Tab: 9, Enter: 13, Escape: 27, " ": 32, End: 35, Home: 36, ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, Backspace: 8, Delete: 46, Shift: 16, Control: 17 };
const key = async (k, modifiers = 0, wait = true) => {
	const vk = codes[k] ?? ({ ".": 190, ",": 188, "@": 50 })[k] ?? k.toUpperCase().charCodeAt(0), code = k === " " ? "Space" : k.length > 1 ? k + (/Shift|Control/.test(k) ? "Left" : "") : /[a-z]/i.test(k) ? "Key" + k.toUpperCase() : /\d/.test(k) ? "Digit" + k : ({ ".": "Period", ",": "Comma", "@": "Digit2" })[k] ?? "";
	const text = modifiers & 2 ? undefined : k === "Enter" ? "\r" : k.length === 1 ? k : undefined, of = { key: k, code, windowsVirtualKeyCode: vk, modifiers };
	await input().invoke_dispatchKeyEvent({ type: text ? "keyDown" : "rawKeyDown", ...of, text, ...(k === "a" && modifiers === 2 ? { commands: ["selectAll"] } : {}) });
	await input().invoke_dispatchKeyEvent({ type: "keyUp", ...of });
	if (wait) await calm();
};
const type = async (s) => { for (const c of s) await key(c, 0, false); await calm(); };
const did = async () => String(await until("did", () => inPage("document.readyState === 'complete' && localStorage.did")));
const begin = async () => {
	await inPage("localStorage.did = ''");
	await UI.ViewManager.ViewManager.instance().showView("chrome-recorder");
	await press("Create recording");
	await until("a new one", () => all("button, devtools-button").find((b) => b.textContent.trim() === "Start recording"));
	await press("Start recording");
	await until("the first steps", () => flow()?.steps?.some((s) => s.type === "navigate"));
	await calm();
};
const end = async () => { await press("End recording"); await until("the end", () => all("button, devtools-button, devtools-select-button").some((b) => /^Replay/.test(b.textContent.trim() || b.title || ""))); };
const short = () => "\n" + flow().steps.map((s) => {
	const { type, selectors, assertedEvents, frame, target, width, height, ...o } = s;
	return [type, frame && "in frame " + frame, target !== "main" && target, JSON.stringify(o), ...(selectors ?? []).map((l) => "\n    " + [].concat(l).join(" >>> ")), ...(assertedEvents ?? []).map((e) => "\n    then " + JSON.stringify(e))].filter(Boolean).join(" ");
}).join("\n");
const exports = async () => {
	const out = [];
	for (const C of [Converters.JSONConverter.JSONConverter, Converters.PuppeteerReplayConverter.PuppeteerReplayConverter, Converters.PuppeteerConverter.PuppeteerConverter, Converters.PuppeteerFirefoxConverter.PuppeteerFirefoxConverter, Converters.LighthouseConverter.LighthouseConverter]) {
		const c = new C("  ");
		const [s, map] = await c.stringify({ ...flow(), title: "Recording" });
		out.push("-- " + c.getFormatName() + " " + c.getFilename({ title: "Recording" }) + " " + JSON.stringify(map ?? null), s.replace(/.*\b(width|height)\b.*\n/g, ""));
	}
	return "\n" + out.join("\n");
};
const replay = async () => {
	await inPage("localStorage.did = ''");
	await press("Replay");
	const cancel = () => all("button, devtools-button").some((b) => b.textContent.trim() === "Cancel replay" || b.title === "Cancel replay");
	await until("the replay", cancel).catch(() => 0);
	await until("its end", () => !cancel()).catch(async (e) => { throw new Error(e.message + " after " + await did() + all(".step, .action").map((n) => n.className).join("|")); });
	for (let was = "", same = 0; same < 10; await sleep(100)) { const now = await did(); same = now === was ? same + 1 : 0; was = now; } // the last page may still come
	const steps = all(".step, .action").map((n) => n.className).join(" ");
	return "\n" + (await did()) + "-- failed steps: " + (steps.match(/is-error/g)?.length ?? 0) + "\n" + all(".error").map(text).join("\n");
};
return { press, flow, calm, mouse, key, type, did, begin, end, short, exports, replay };
})()`

// recorderFlows are what is done on a page, and which.
var recorderFlows = []struct{ name, at, script string }{
	{"form", "/form", `await rec.mouse("q('#named')"); await rec.type("Ada Lovelace"); await rec.mouse("q('.mail')"); await rec.type("a@b.c"); await rec.mouse("q('[type=password]')"); await rec.type("s3cret");
await rec.mouse("q('[type=checkbox]')"); await rec.mouse("q('[value=post]').parentNode", {dx: 40}); await rec.mouse("q('textarea')"); await rec.type("one"); await rec.key("Enter"); await rec.type("two");
await rec.key("Tab"); await rec.key("ArrowUp"); await rec.key("Tab"); await rec.key("ArrowRight");
await use.inPage("q = document.querySelector('select'); q.focus()"); await rec.key("ArrowDown"); await rec.key("ArrowDown");
await rec.mouse("q('[name=go] b')"); await rec.mouse("q('#ok')");`},
	{"menu", "/menu", `await rec.mouse("q('nav button')"); await rec.mouse("q('[data-qa]')"); await rec.mouse("q('nav button')"); await rec.mouse("q('nav li span')"); await rec.mouse("q('nav button')"); await rec.mouse("q('nav .last')");
await rec.mouse("q('summary')"); await rec.mouse("q('.in')", {times: 2}); await rec.mouse("q('[popovertarget]')"); await rec.mouse("q('#pop button')"); await rec.key("Escape");
await rec.mouse("q('#ask')"); await rec.mouse("q('[value=no]')"); await rec.mouse("q('x-box').shadowRoot.querySelector('i')"); await rec.mouse("q('rect')"); await rec.mouse("q('#ask')", {button: "right"}); await rec.mouse("q('#ask')", {button: "middle"});`},
	{"links", "/links", `await rec.mouse("q('#jump')"); await rec.mouse("q('#state')"); await rec.mouse("q('a')"); await rec.mouse("frames[0].document.querySelector('button')"); await rec.mouse("frames[0].document.querySelector('input')"); await rec.type("ab");
await rec.mouse("q('a[href=\"/links\"]')"); await rec.mouse("q('#late')"); await use.until("late", () => use.inPage("location.search === '?late' && document.readyState === 'complete'")); await rec.calm();
await use.inPage("history.back()"); await use.until("back", () => use.inPage("location.pathname === '/links' && document.readyState === 'complete'")); await rec.calm();`},
	{"keys", "/keys", `await rec.key("k", 2); await rec.type("abc"); await rec.key("a", 2); await rec.type("New"); await rec.key("Tab"); await rec.key("End"); await rec.type("1"); await rec.key("Backspace"); await rec.key("Tab"); await rec.type("Text");
await rec.key("Tab"); await rec.key(" "); await rec.key("Enter"); await rec.key("Tab"); await rec.key("ArrowDown"); await rec.key("Tab", 8); await rec.key("Escape");`},
}

// TestRecorderUse records what is done on a page with the Recorder panel, exports it in all
// formats and replays it, and compares each with testdata/recorder/use, Chromium 162's own.
// DEVTOOLS_CHROMIUM names that browser, to ask it again.
func TestRecorderUse(t *testing.T) {
	for _, f := range recorderFlows {
		t.Run(f.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, ok := recorderSite[r.URL.Path]
				if r.URL.Path == "/state" { // that is an address in /links
					body, ok = recorderSite["/links"], true
				}
				if !ok {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", savedType(r.URL.Path))
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
			host := strings.TrimPrefix(srv.URL, "http://")
			run := func(b networkBrowser) string {
				b.inTools("(async () => { " + networkUse + "; " + recorderUse + "; return 1 })()")
				var out strings.Builder
				for _, s := range [][2]string{
					{"steps", "await rec.begin(); " + f.script + " await rec.end(); return rec.short();"},
					{"did", `return "\n" + await rec.did();`},
					{"exports", "return rec.exports();"},
					{"replay", "return rec.replay();"},
				} {
					start := time.Now()
					got := b.inTools("(async () => { try { " + s[1] + " } catch (e) { return 'FAILED ' + e + e.stack + rec.short() } })()")
					t.Logf("%s: %v", s[0], time.Since(start).Round(time.Millisecond))
					var text string
					if json.Unmarshal([]byte(got), &text) == nil {
						got = text
					}
					out.WriteString("== " + s[0] + strings.ReplaceAll(got, host, "HOST") + "\n")
					if strings.HasPrefix(got, "FAILED") {
						break
					}
				}
				said := regexp.MustCompile(`(?m)[ \t\r]+$`).ReplaceAllString(out.String(), "")
				// The title is there or not, as the page or the tools are faster; lengths of text have other last digits.
				said = regexp.MustCompile(`(\btitle\W+)(Sent|Second|Links)(["'])`).ReplaceAllString(said, "$1$3")
				return regexp.MustCompile(`((?:offset[XY]"?|\b[xy]): ?)([\d.]+)`).ReplaceAllStringFunc(said, func(s string) string {
					at := strings.LastIndexAny(s, ": ") + 1
					v, _ := strconv.ParseFloat(s[at:], 64)
					return s[:at] + strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
				})
			}
			file := "testdata/recorder/use/" + f.name + ".txt"
			if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
				c := openChromiumTools(t, chromium, srv.URL+f.at)
				c.open()
				text := run(c)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			g := &gomiumTools{t: t, r: openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+f.at)}
			g.open()
			got := run(g)
			if dir := os.Getenv("GOMIUM_SHOTS"); dir != "" {
				_ = os.WriteFile(filepath.Join(dir, "recorder-"+f.name+".txt"), []byte(got), 0o600)
			}
			parts := strings.Split(got, "== ")
			for i, w := range strings.Split(strings.ReplaceAll(string(want), "\r", ""), "== ") {
				if one := append(parts, make([]string, i+1)...)[i]; one != w {
					t.Errorf("--- got\n%s\n--- in Chromium\n%s", without(one, w), without(w, one))
				}
			}
		})
	}
}
