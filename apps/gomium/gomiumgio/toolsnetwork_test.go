package gomiumgio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/devtools"
)

// networkUse is what a web developer does in the Network panel: functions of the panels'
// own, run in the tools.
const networkUse = `globalThis.use = await (async () => {
const at = (p) => import("devtools://devtools/bundled/" + p);
const [Common, SDK, UI, Workspace, Persistence, Network, Logs, HAR, Host, Platform] = await Promise.all(["core/common/common.js", "core/sdk/sdk.js", "ui/legacy/legacy.js", "models/workspace/workspace.js", "models/persistence/persistence.js", "panels/network/network.js", "models/logs/logs.js", "models/har/har.js", "core/host/host.js", "core/platform/platform.js"].map(at));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const until = async (what, fn) => { for (let i = 0; i < 400; i++) { const v = await fn(); if (v) return v; await sleep(50); } throw new Error("too long: " + what); };
const all = (q, from = document, out = []) => { for (const e of from.querySelectorAll("*")) { if (e.matches(q)) out.push(e); if (e.shadowRoot) all(q, e.shadowRoot, out); } return out; };
const text = (e) => { let s = ""; const walk = (n) => { if (n.nodeType === 3) s += n.data; else if (n.nodeName !== "STYLE") for (const c of n.nodeName === "SLOT" && n.assignedNodes().length ? n.assignedNodes() : (n.shadowRoot ?? n).childNodes) walk(c); }; walk(e); return s.replace(/\s+/g, " ").trim(); };
const requests = () => Logs.NetworkLog.NetworkLog.instance().requests().filter((r) => !r.url().endsWith("/favicon.ico"));
const main = () => SDK.TargetManager.TargetManager.instance().primaryPageTarget();
const calm = async () => { for (let n = -1, same = 0; same < 6; await sleep(100)) { const now = requests().length * 1000 + requests().filter((r) => r.finished).length; same = now === n ? same + 1 : 0; n = now; } };
const inPage = async (expression) => (await main().runtimeAgent().invoke_evaluate({expression, returnByValue: true})).result?.value;
const reload = async () => {
	const was = await inPage("performance.timeOrigin");
	main().model(SDK.ResourceTreeModel.ResourceTreeModel).reloadPage();
	await until("the page", async () => { const now = await inPage("document.readyState === 'complete' && performance.timeOrigin"); return now && now !== was; });
	await calm();
};
const overriding = () => Common.Settings.Settings.instance().resolve(Persistence.NetworkPersistenceManager.persistenceNetworkOverridesEnabledSettingDescriptor);
const lines = (l) => "\n" + l.join("\n");
const tab = (panel) => { const i = panel.networkItemView?.element, p = i && all("devtools-tabbed-pane", i)[0]?.getWidget(); return { item: i, id: p?.selectedTabId, view: p?.visibleView?.element }; };
const hidden = (n) => Network.NetworkLogView.isRequestFilteredOut(n);
const folders = () => Persistence.IsolatedFileSystemManager.IsolatedFileSystemManager.instance().fileSystems().filter((f) => f.type() === "overrides");
const panel = async () => { await UI.ViewManager.ViewManager.instance().showView("network"); return Network.NetworkPanel.NetworkPanel.instance(); };
return { Common, SDK, UI, Workspace, Persistence, Network, Logs, HAR, Host, Platform, at, sleep, until, all, text, requests, main, calm, reload, inPage, panel, tab, overriding, folders, lines, hidden };
})()`

// usePage asks for one thing after another, so that the list has an order.
const usePage = `<!doctype html><title>Use</title><link rel=icon href="data:,"><body><script>
var bench = () => 0;
var done = false;
(async () => {
	const get = (u, o) => fetch(u, o).then((r) => r.arrayBuffer()).catch(() => 0);
	await get("/data/one.json?q=a%20b&q=2&empty#part", {headers: {"X-Mine": "it's \"quoted\" $HOME %PATH% !"}});
	await get("/post", {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({text: "it's \"quoted\" & <b> \\ caf\u00e9 $x %y% !z", n: [1, 2]})});
	await get("/form", {method: "POST", body: new URLSearchParams({a: "1 2", b: "\u00e9&=", c: ""})});
	await get("/put", {method: "PUT", body: "line one\nline two\r\n\ttab"});
	for (const u of ["/cookies", "/cookies?again", "/moved", "/missing", "/binary", "/page.html", "/data.xml", "/broken.json", "/jsonp.js", "/latin", "/picture.svg"]) await get(u);
	for (const u of ["/picture.png", "/picture.svg?image"]) await new Promise((r) => { const i = new Image(); i.onload = i.onerror = r; i.src = u; });
	await new Promise((r) => { const e = new EventSource("/events"); e.onerror = () => { e.close(); r(); }; });
	await new Promise((r) => { const f = document.createElement("iframe"); f.onload = r; f.src = "/frame"; document.body.append(f); });
	done = true;
})();
</script>`

// networkPages answers what the tests of the Network panel ask for.
func networkPages(rw http.ResponseWriter, r *http.Request) {
	kind, body := "text/plain", "text one\ntext two\n"
	switch r.URL.Path {
	case "/":
		kind, body = "text/html", `<!doctype html><title>Use</title><link rel=icon href="data:,"><link rel=stylesheet href=/site.css><script src="/site.js?v=1"></script><script>var bench = () => 0</script><h1 id=h>Original</h1><p id=who>`
	case "/site.css":
		kind, body = "text/css", "h1 { color: rgb(1, 2, 3) }"
	case "/site.js":
		kind, body = "text/javascript", "globalThis.said = 'original'"
	case "/data/one.json":
		kind, body = "application/json", `{"from":"server","list":[1,2,3]}`
	case "/use":
		kind, body = "text/html; charset=utf-8", usePage
	case "/fonts":
		kind, body = "text/html; charset=utf-8", `<!doctype html><title>Fonts</title><link rel=icon href="data:,"><style>
@font-face { font-family: A; src: url(/font/bold.woff2); } @font-face { font-family: B; src: url(/font/variable.ttf); }
@font-face { font-family: C; src: url(/font/broken.woff2); } @font-face { font-family: D; src: url(/font/plain); }</style>
<p style="font-family: A">one<p style="font-family: B">two<p style="font-family: C">three<p style="font-family: D">four`
	case "/font/bold.woff2", "/font/variable.ttf", "/font/plain", "/font/broken.woff2":
		file := map[string]string{"bold.woff2": "raster/roboto/Roboto-Bold.woff2", "variable.ttf": "content/testdata/variable.ttf", "plain": "raster/roboto/Roboto-Medium.woff2"}[path.Base(r.URL.Path)]
		kind, body = map[string]string{".woff2": "font/woff2", ".ttf": "font/ttf", "": "application/octet-stream"}[path.Ext(r.URL.Path)], "not a font"
		if file != "" {
			b, err := os.ReadFile("../../../pkg/web/" + file)
			if err != nil {
				body = err.Error()
			} else {
				body = string(b)
			}
		}
	case "/pictures":
		kind, body = "text/html", `<!doctype html><title>Pictures</title>
<img src="/picture.png?n=01 parser">
<style>.b { background: url("/picture.png?n=02 style") }</style>
<div class=b>a</div>
<script>
const P = "/picture.png?n=";
new Image().src = P + "03 script";
function f() { const i = new Image(); i.src = P + "04 function"; }
f();
document.body.insertAdjacentHTML("beforeend", "<img src='" + P + "05 inserted'>");
{ const i = document.createElement("img"); i.setAttribute("src", P + "06 attribute"); document.body.append(i); }
{ const i = document.createElement("img"); i.srcset = P + "07 srcset 1x"; document.body.append(i); }
setTimeout(function later() { new Image().src = P + "08 timer"; }, 20);
Promise.resolve().then(function then() { new Image().src = P + "09 then"; });
(async function wait() { await null; new Image().src = P + "10 await"; await fetch("/data/one.json"); new Image().src = P + "11 after fetch"; })();
{ const i = new Image(); i.onload = function loaded() { new Image().src = P + "12 load"; }; i.src = P + "12 a"; }
{ const d = document.createElement("div"); d.style.background = "url('" + P + "13 inline style')"; d.textContent = "x"; document.body.append(d); }
(async () => { for (const n of ["14 a", "14 b", "14 c"]) await new Promise((r) => { const i = new Image(); i.onload = i.onerror = r; i.src = P + n; }); })();
{ const i = new Image(); i.src = P + "15 first"; i.src = P + "15 second"; }
// not here: Gomium doesn't load a poster that a script gives
onload = () => { new Image().src = P + "17 onload"; setTimeout(() => { fetch("/data/one.json").then((r) => r.text()).then(() => { new Image().src = P + "last"; }); }, 300); };
</script>`
	case "/frame":
		kind, body = "text/html", `<!doctype html><title>Frame</title><script>fetch("/data/in-frame.txt")</script>`
	case "/post", "/form", "/put":
		kind, body = "application/json", `{"got":true}`
	case "/picture.png":
		var b bytes.Buffer
		_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 20, 10)))
		kind, body = "image/png", b.String()
	case "/picture.svg":
		kind, body = "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" width="30" height="40"></svg>`
	case "/drip": // it goes on when /drip/on is asked for
		on := make(chan bool, 8)
		drips.Store(r.Host+r.FormValue("of"), on)
		rw.Header().Set("Content-Type", r.FormValue("type"))
		for _, part := range r.URL.Query()["part"] {
			_, _ = io.WriteString(rw, part)
			rw.(http.Flusher).Flush()
			select {
			case <-on:
			case <-r.Context().Done():
				return
			}
		}
		return
	case "/drip/on":
		if on, ok := drips.Load(r.Host + r.FormValue("of")); ok {
			on.(chan bool) <- true
		}
	case "/stream":
		kind, body = "text/html", "<!doctype html><title>Stream</title><link rel=icon href=\"data:,\"><body><script>var bench = () => 0;</script>"
	case "/binary":
		kind, body = "application/octet-stream", "\x00\x01\x02\xffabc\r\n"
	case "/page.html":
		kind, body = "text/html", "<!doctype html><title>A page</title><p>Some text"
	case "/data.xml":
		kind, body = "application/xml", `<a><b c="d">text</b></a>`
	case "/broken.json":
		kind, body = "application/json", `{"a":`
	case "/jsonp.js":
		kind, body = "text/javascript", `callback({"a":[1,{"b":null}]})`
	case "/latin":
		kind, body = "text/plain; charset=iso-8859-1", "caf\xe9"
	case "/say":
		kind, body = r.FormValue("type"), r.FormValue("text")
		if n, _ := strconv.Atoi(r.FormValue("times")); n > 0 {
			body = strings.Repeat(body, n)
		}
		if s, _ := strconv.Atoi(r.FormValue("status")); s > 0 {
			rw.Header().Set("Content-Type", kind)
			if r.FormValue("cached") == "" {
				rw.Header().Set("Cache-Control", "no-store")
			}
			rw.WriteHeader(s)
		}
	case "/cookies":
		rw.Header().Add("Set-Cookie", "first=1; Path=/; HttpOnly")
		rw.Header().Add("Set-Cookie", "second=2; Max-Age=1000; SameSite=Strict")
		rw.Header().Add("Set-Cookie", "bad=3; Secure; Domain=example.com")
	case "/moved":
		http.Redirect(rw, r, "/data/one.json", http.StatusFound)
		return
	case "/missing":
		http.NotFound(rw, r)
		return
	case "/events":
		rw.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(rw, "retry: 100000\n\nid: 1\ndata: one\n\nevent: mine\ndata: {\"a\":1}\ndata: more\n\n")
		return
	}
	rw.Header().Set("Content-Type", kind)
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("X-From", "server")
	_, _ = io.WriteString(rw, body)
}

type networkStep struct {
	name, script string
	before       func(dir string) // what happens outside of the browser
}

// networkOpened opens a page that asks for many kinds of things.
// drips are the answers of /drip that wait, by who they are for.
var drips sync.Map

var networkOpened = networkStep{"list", `await use.panel();
await use.main().runtimeAgent().invoke_evaluate({expression: "document.cookie = 'mine=1'"});
await use.main().pageAgent().invoke_navigate({url: (await use.inPage("location.origin")) + "/use"});
await use.until("the page", () => use.inPage("location.pathname === '/use' && done"));
await use.calm();
return use.lines(use.requests().map((r) => [r.name(), r.requestMethod, r.statusCode, r.mimeType, r.resourceType().name(), r.resourceSize, r.localizedFailDescription].join(" ")));`, nil}

// networkSteps are done one after another in Gomium's tools and in Chromium's. Each gives
// what is compared, as text.
var networkSteps = map[string][]networkStep{
	"use": {
		networkOpened,
		{"copy", `const host = use.Host.InspectorFrontendHost.InspectorFrontendHostInstance, was = host.copyText;
const out = [];
let got;
host.copyText = (t) => { got = t; }; // the clipboard is the person's
try {
	for (const name of ["one.json", "post", "form", "put", "binary"]) {
		const r = use.requests().find((r) => r.name().startsWith(name)), items = [];
		const menu = new use.UI.ContextMenu.ContextMenu(new MouseEvent("contextmenu"));
		use.Network.NetworkPanel.NetworkPanel.instance().networkLogView.handleContextMenuForRequest(menu, r);
		const walk = (l, at) => { for (const i of l) if (i.subItems) walk(i.subItems, at + i.label + " > "); else if (i.type !== "separator") items.push([at + i.label, i.id, i.enabled]); };
		walk(menu.buildDescriptor().subItems, "");
		if (!out.length) out.push("MENU " + items.map((i) => i[0] + (i[2] ? "" : " (off)")).join("\n     "));
		for (const [label, id] of items) {
			if (!label.startsWith("Copy") || label.includes("all")) continue;
			got = undefined;
			menu.invokeHandler(id);
			for (let i = 0; i < 40 && got === undefined; i++) await use.sleep(25);
			out.push("--- " + name + ": " + label + "\n" + got);
		}
	}
} finally { host.copyText = was; }
return use.lines(out);`, nil},
		{"har", `const HAR = use.HAR;
const l = use.requests(), out = [];
for (const sanitize of [true, false]) {
	const log = JSON.parse(JSON.stringify(await HAR.Log.Log.build(l, {sanitize})));
	out.push(JSON.stringify([log.version, log.creator.name, log.pages.map((p) => [p.id, Object.keys(p.pageTimings)])]));
	for (const e of log.entries) {
		for (const h of [...e.request.headers, ...e.response.headers]) if (h.name.toLowerCase() === "date") h.value = "DATE";
		for (const k of Object.keys(e.timings)) if (e.timings[k] > 0) e.timings[k] = "some";
		for (const k of ["startedDateTime", "time", "connection", "_initiator", "_connectionId"]) if (e[k] !== undefined && e[k] !== null) e[k] = typeof e[k];
		for (const k of ["headersSize", "_transferSize"]) if (e.response[k] > 0) e.response[k] = "some";
		if (e.request.headersSize > 0) e.request.headersSize = "some";
		for (const c of e.response.cookies) if (c.expires) c.expires = typeof c.expires;
		for (const c of e.request.cookies) if (c.expires) c.expires = typeof c.expires;
		for (const m of e._eventSourceMessages ?? []) m.time = typeof m.time;
		if (sanitize) out.push([e.request.url, e.pageref, e.request.cookies.length, e.response.cookies.length, e.request.headers.length, e.response.headers.length].join(" "));
		else out.push(JSON.stringify(e, null, 1));
	}
}
return use.lines(out);`, nil},
	},
	"filters": {
		networkOpened,
		{"filters", `const view = (await use.panel()).networkLogView, out = [];
const names = () => view.flatNodesList().filter((n) => n.request?.() && !use.hidden(n)).map((n) => n.request().name());
for (const f of ["json", "-json", "/^.*\\.(png|svg)/", "method:POST", "-method:GET", "status-code:404", "status-code:302", "mime-type:image/png", "larger-than:50", "larger-than:1k", "domain:*", "domain:nowhere", "has-response-header:set-cookie", "has-response-header:X-From", "has-request-header:x-mine", "set-cookie-name:first", "set-cookie-value:2", "cookie-name:mine", "cookie-value:1", "cookie-path:/", "is:from-cache", "is:running", "resource-type:fetch", "resource-type:image", "scheme:http", "url:one", "priority:High", "priority:Low", "mixed-content:all", "has-overrides:no", "json method:GET", "form post"]) {
	view.setTextFilterValue(f);
	await use.sleep(60);
	out.push(f + " -> " + names().join(" "));
}
view.setTextFilterValue("");
return use.lines(out);`, nil},
		{"search", `const {SearchConfig} = (await use.at("models/workspace/workspace.js")).SearchConfig;
const scope = new use.Network.NetworkSearchScope.NetworkSearchScope(use.Logs.NetworkLog.NetworkLog.instance()), out = [];
for (const [q, ignoreCase, regex] of [["ONE", true, false], ["ONE", false, false], ["x-from", true, false], ["caf\u00e9", true, false], ["\"got\":true", true, false], ["li.e t", true, true], ["some text", true, false], ["quoted", true, false], ["nowhere to be seen", true, false]]) {
	const l = [];
	await new Promise((r) => scope.performSearch(new SearchConfig(q, ignoreCase, regex), new use.Common.Progress.Progress(), (x) => l.push(x), r));
	out.push(q + ":");
	for (const x of l) for (let i = 0; i < x.matchesCount(); i++) out.push("  " + [x.label(), x.matchLabel(i), x.matchColumn(i), x.matchLength(i), x.matchLineContent(i)].join(" | "));
}
return use.lines(out);`, nil},
	},
	"blocking": { // requests that are blocked or slower, by pattern, and own profiles
		networkOpened,
		{"blocking", `const M = use.SDK.NetworkManager, multi = M.MultitargetNetworkManager.instance(), rules = multi.requestConditions, main = use.main(), out = [];
const ask = async (js) => (await main.runtimeAgent().invoke_evaluate({expression: "(async () => { " + js + " })()", awaitPromise: true, returnByValue: true})).result.value;
const last = () => { const r = use.requests().at(-1); return r ? [r.name(), r.localizedFailDescription, r.blockedReason(), r.finished, r.failed, r.resourceType().name(), !!multi.appliedRequestConditions(r)].join(" ") : ""; };
const rule = (p, c) => M.RequestCondition.create(M.RequestURLPattern.create(p), c);
rules.clear();
rules.conditionsEnabled = true;
for (const p of ["*://*:*/data/*", "*://*:*/data/one.json", "/data/*", "*://*/data/*", "*://127.0.0.1:*/*", "*://127.0.0.1/*", "*.json", "*://*:*/DATA/*", "*://*:*/data/:name", "*://*:*/data/{one,two}.json", "*://*:*/data/*?a=1", "*://*:*/data/*\\?a=1", "https://*:*/*", "http{s}?://*:*/data/*", "", "(.*)", "*://*:*/data/one.json#x"]) {
	const valid = M.RequestURLPattern.isValidPattern(p);
	out.push("pattern " + p + ": " + valid);
	if (valid !== "valid") continue;
	rules.clear();
	rules.add(rule(p, M.BlockingConditions));
	await rules.conditionsAppliedForTest();
	for (const u of ["/data/one.json", "/data/one.json?a=1"]) out.push("  " + u + " " + await ask("return fetch('" + u + "').then((r) => r.text(), (e) => e.name + ': ' + e.message)"));
	await use.sleep(80);
	out.push("  " + last());
}
rules.clear();
rules.add(rule("*://*:*/picture.png", M.BlockingConditions), rule("*://*:*/site.*", M.BlockingConditions), rule("*://*:*/frame", M.BlockingConditions));
await rules.conditionsAppliedForTest();
out.push("picture " + await ask("return new Promise((r) => { const i = new Image(); i.onload = () => r('there'); i.onerror = () => r('error'); i.src = '/picture.png?n=1'; })"), last());
out.push("picture, no query " + await ask("return new Promise((r) => { const i = new Image(); i.onload = () => r('there'); i.onerror = () => r('error'); i.src = '/picture.png'; })"), last());
rules.conditionsEnabled = false;
await rules.conditionsAppliedForTest();
await main.networkAgent().invoke_setCacheDisabled({cacheDisabled: true});
const had = use.requests().length;
out.push("picture, cache off " + await ask("return new Promise((r) => { const i = new Image(); i.onload = () => r('there'); i.onerror = () => r('error'); i.src = '/picture.png'; })"));
await use.sleep(100);
out.push("  asked for again: " + (use.requests().length - had));
await main.networkAgent().invoke_setCacheDisabled({cacheDisabled: false});
rules.conditionsEnabled = true;
await rules.conditionsAppliedForTest();
out.push("script " + await ask("return new Promise((r) => { const i = document.createElement('script'); i.onload = () => r('there'); i.onerror = () => r('error'); i.src = '/site.js'; document.head.append(i); })"), last());
out.push("style sheet " + await ask("return new Promise((r) => { const i = document.createElement('link'); i.rel = 'stylesheet'; i.onload = () => r('there'); i.onerror = () => r('error'); i.href = '/site.css'; document.head.append(i); })"), last());
out.push("frame " + await ask("return new Promise((r) => { const i = document.createElement('iframe'); i.onload = () => { let t = 'far'; try { t = i.contentDocument.title; } catch {} r(t); }; i.src = '/frame'; document.body.append(i); })"), last());
out.push("XMLHttpRequest " + await ask("return new Promise((r) => { const x = new XMLHttpRequest(); x.onloadend = () => r(x.status + ' ' + x.readyState); x.open('GET', '/site.js'); x.send(); })"), last());
for (const c of rules.conditions) c.enabled = false;
await rules.conditionsAppliedForTest();
out.push("rules off " + await ask("return fetch('/site.js').then((r) => r.text(), (e) => e.name)"));
for (const c of rules.conditions) c.enabled = true;
rules.conditionsEnabled = false;
await rules.conditionsAppliedForTest();
out.push("all off " + await ask("return fetch('/site.js').then((r) => r.text(), (e) => e.name)"));
out.push(JSON.stringify([...rules.conditions].map((c) => c.toSetting())));
rules.clear();
return use.lines(out);`, nil},
		{"slower", `const M = use.SDK.NetworkManager, multi = M.MultitargetNetworkManager.instance(), rules = multi.requestConditions, main = use.main(), out = [];
const ask = async (js) => (await main.runtimeAgent().invoke_evaluate({expression: "(async () => { " + js + " })()", awaitPromise: true, returnByValue: true})).result.value;
const took = async (u, want = 0) => { const [ms, n] = await ask("const t = performance.now(); const r = await fetch('" + u + "').then((r) => r.text(), (e) => e.name); return [Math.round(performance.now() - t), r.length]"); return (ms >= want - 20 && ms < want + 700 ? "about " + want : ms) + "," + n; };
const about = () => ask("const c = navigator.connection; return [navigator.onLine, c?.effectiveType, c?.type, c?.saveData].join()");
const own = (key, download, upload, latency) => ({key, title: key, download, upload, latency});
const big = "/say?type=text/plain&text=abcdefghij&times=5000", small = "/data/one.json";
out.push("as it is " + await took(small) + " " + await about());
const slow = own("USER_CUSTOM_NETWORK_SETTING_1", 50000, 50000, 400), latent = own("USER_CUSTOM_NETWORK_SETTING_2", -1, -1, 800);
use.Common.Settings.Settings.instance().resolve(use.SDK.SDKSettings.customNetworkConditionsSettingDescriptor).set([slow, latent]);
multi.setNetworkConditions(slow);
await rules.conditionsAppliedForTest();
out.push("own profile " + await took(small, 400) + " " + await took(big, 1400) + " " + await about());
multi.setNetworkConditions(latent);
await rules.conditionsAppliedForTest();
out.push("only late " + await took(small, 800) + " " + await took(big, 800) + " " + await about());
rules.conditionsEnabled = true;
rules.add(M.RequestCondition.create(M.RequestURLPattern.create("*://*:*/data/*"), own("USER_CUSTOM_NETWORK_SETTING_3", -1, -1, 1400)));
await rules.conditionsAppliedForTest();
out.push("one address slower still " + await took(small, 1400) + " " + await took(big, 800));
const r = use.requests().filter((r) => r.url().endsWith(small)).at(-1);
out.push("told of the rule: " + multi.appliedRequestConditions(r)?.urlPattern);
multi.setNetworkConditions(M.NoThrottlingConditions);
await rules.conditionsAppliedForTest();
out.push("only that address " + await took(small, 1400) + " " + await took(big));
rules.clear();
multi.setNetworkConditions(M.OfflineConditions);
await rules.conditionsAppliedForTest();
out.push("offline " + await took(small) + " " + await about() + " " + use.requests().at(-1).localizedFailDescription);
multi.setNetworkConditions(M.NoThrottlingConditions);
await rules.conditionsAppliedForTest();
out.push("back " + await took(small) + " " + await about());
rules.conditionsEnabled = false;
use.Common.Settings.Settings.instance().resolve(use.SDK.SDKSettings.customNetworkConditionsSettingDescriptor).set([]);
return use.lines(out);`, nil},
	},
	"log": { // what the panel does with its rows as a whole
		networkOpened,
		{"options", `const panel = await use.panel(), view = panel.networkLogView, settings = use.Common.Settings.Settings.instance(), out = [];
const rows = () => { const l = []; const walk = (n, d) => { for (const c of n.children) { if (!use.hidden(c)) l.push(" ".repeat(d) + (c.request?.()?.name() ?? "[" + c.displayName + "]")); walk(c, d + 1); } }; walk(view.dataGrid.rootNode(), 0); return l.join(" | "); };
const bar = () => use.all(".toolbar-text, .summary-toolbar span", view.element).map(use.text).join(" / ").replace(/\d+(\.\d+)? (ms|s|min)\b/g, "TIME");
const set = async (name, v) => { settings.createSetting(name, false).set(v); await use.sleep(300); };
out.push("as it is: " + rows());
for (const n of ["network-hide-data-url", "network-show-blocked-cookies-only-setting", "network-only-blocked-requests", "network-only-third-party-setting", "network-invert-filter", "network-log-large-rows", "network.group-by-frame"]) {
	await set(n, true);
	out.push(n + ": " + rows());
	await set(n, false);
}
for (const kinds of [{"Fetch and XHR": true}, {Document: true}, {Image: true, Stylesheet: true}, {Other: true}, {"Socket": true}]) {
	settings.createSetting("network-resource-type-filters", {}).set({...kinds});
	await use.sleep(300);
	out.push(JSON.stringify(kinds) + ": " + rows());
}
settings.createSetting("network-resource-type-filters", {}).set({all: true});
await use.sleep(300);
out.push("all: " + rows());
return use.lines(out);`, nil},
		{"import", `const panel = await use.panel(), view = panel.networkLogView, out = [];
const log = use.Logs.NetworkLog.NetworkLog.instance();
const har = {log: await use.HAR.Log.Log.build(use.requests(), {sanitize: false})}, text = JSON.stringify(har);
const show = async (l) => { for (const r of l) { const d = await r.requestContentData(), c = r.initiator(); out.push([r.name(), r.requestMethod, r.statusCode, r.mimeType, r.resourceType().name(), r.finished, r.fromCache?.() ?? r.cached(), r.requestFormData && await r.requestFormData(), r.resourceSize, r.protocol, r.remoteAddress().replace(/:\d+/, ":PORT"), r.priority(), c?.type, c?.stack?.callFrames?.length, r.responseHeaders.length, r.requestHeaders().length, r.responseCookies?.length, r.includedRequestCookies().length, "error" in d ? d.error : d.isTextContent ? d.text.slice(0, 40).replace(/\s/g, " ") : (d.base64 || "").slice(0, 30), r.redirectSource()?.name(), r.isImportedRequest?.()].join(",")); } };
log.reset(true);
await use.sleep(200);
await view.onLoadFromFile(new File([text], "a.har"));
await use.sleep(300);
out.push("rows: " + view.flatNodesList().length);
await show(log.requests().filter((r) => !r.url().endsWith("/favicon.ico")));
const said = [];
const l = use.Common.Console.Console.instance().addEventListener("messageAdded", (e) => said.push(e.data.text));
for (const bad of ["", "{", "{}", '{"log":{}}', '{"log":{"version":"1.2","creator":{"name":"a","version":"1"},"entries":[]}}', '{"log":{"version":"1.2","creator":{"name":"a","version":"1"},"entries":[{"startedDateTime":"2026-01-02T03:04:05Z","time":10,"request":{"method":"GET","url":"http://a.test/b","httpVersion":"h2","cookies":[],"headers":[],"queryString":[],"headersSize":-1,"bodySize":-1},"response":{"status":200,"statusText":"","httpVersion":"h2","cookies":[],"headers":[],"content":{"size":3,"mimeType":"text/plain","text":"YWJj","encoding":"base64"},"redirectURL":"","headersSize":-1,"bodySize":-1},"cache":{},"timings":{"send":1,"wait":2,"receive":7}}]}}']) {
	log.reset(true);
	await view.onLoadFromFile(new File([bad], "b.har"));
	await use.sleep(100);
	out.push("from " + bad.slice(0, 30) + ": " + said.splice(0).join(" "));
	await show(log.requests());
}
use.Common.EventTarget.removeEventListeners([l]);
log.reset(true);
return use.lines(out);`, nil},
		{"preserved", `const settings = use.Common.Settings.Settings.instance(), out = [], main = use.main();
const keep = settings.resolve(use.SDK.SDKSettings.preserveNetworkLogSettingDescriptor);
const log = use.Logs.NetworkLog.NetworkLog.instance(), names = () => log.requests().filter((r) => !r.url().endsWith("/favicon.ico")).map((r) => r.name() + (r.preserved ? "*" : "")).join(" ");
const go = async (u) => { await main.pageAgent().invoke_navigate({url: u}); await use.until("the page", async () => { const [at, s] = (await use.inPage("location.pathname + ' ' + document.readyState")).split(" "); return u.endsWith(at) && s === "complete"; }); await use.calm(); };
const at = await use.inPage("location.origin");
await go(at + "/page.html");
out.push("another page: " + names());
keep.set(true);
await go(at + "/");
out.push("kept: " + names());
await use.reload();
out.push("kept, again: " + names());
out.push("bodies: " + (await Promise.all(log.requests().filter((r) => !r.url().endsWith("/favicon.ico")).map(async (r) => { const d = await r.requestContentData(); return "error" in d ? d.error : d.text.length; }))).join(" "));
const view = (await use.panel()).networkLogView;
out.push("pages: " + new Set(log.requests().map((r) => use.SDK.PageLoad.PageLoad.forRequest(r)?.id)).size);
keep.set(false);
await go(at + "/page.html");
out.push("not kept: " + names());
log.setIsRecording(false);
await go(at + "/");
out.push("not recorded: " + names());
log.setIsRecording(true);
await use.reload();
out.push("recorded: " + names());
return use.lines(out);`, nil},
		{"pictures", `const panel = await use.panel(), settings = use.Common.Settings.Settings.instance(), out = [];
const film = settings.createSetting("network-record-film-strip-setting", false), over = settings.createSetting("network-log-show-overview", true);
const find = (q) => use.all(q, panel.element);
over.set(true);
await use.sleep(400);
out.push("overview: " + find(".network-overview").length + " " + find(".network-overview canvas").map((c) => c.width > 100 && c.getContext("2d").getImageData(0, 0, c.width, c.height).data.some((v) => v)).join());
out.push("times: " + find(".resources-dividers-label-bar .resources-divider-label").some((e) => /\d+ ms/.test(e.textContent)));
film.set(true);
await use.sleep(300);
out.push("before: " + find(".film-strip-view").map(use.text).join());
await use.reload();
for (let i = 0; i < 100 && !find(".film-strip-view .frame").length && !/No frames/.test(find(".film-strip-view").map(use.text).join()); i++) await use.sleep(50);
out.push("then: " + find(".film-strip-view").map(use.text).join().replace(/[\d.]+ (ms|s)/g, "TIME").slice(0, 100));
const l = find(".film-strip-view .frame");
out.push("pictures: " + (l.length > 0) + " " + l.every((f) => /\d+(\.\d+)? (ms|s)/.test(use.text(f))) + " " + l.every((f) => f.querySelector("img")?.src.startsWith("data:image/")));
film.set(false);
over.set(false);
await use.sleep(300);
out.push("off: " + find(".film-strip-view").length + " " + find(".network-overview").length);
over.set(true);
return use.lines(out);`, nil},
	},
	"initiators": { // which line asked for a picture
		networkOpened,
		{"initiators", `const main = use.main(), out = [], at = await use.inPage("location.origin");
const show = (i) => [i.type, i.url?.replace(at, ""), i.lineNumber, i.columnNumber, (() => { const l = []; for (let s = i.stack; s; s = s.parent) l.push((s.description ?? "") + "(" + s.callFrames.map((f) => f.functionName + "@" + f.url.replace(at, "") + ":" + f.lineNumber + ":" + f.columnNumber).join(" ") + ")"); return l.join(" < "); })()].join(" ");
let had = [];
main.model(use.SDK.NetworkManager.NetworkManager).addEventListener("RequestStarted", (e) => had.push(e.data.request));
await main.pageAgent().invoke_navigate({url: at + "/pictures"});
await use.until("all of them", () => had.some((r) => r.url().endsWith("n=last")));
await use.calm();
for (const r of had.filter((r) => /n=/.test(r.url())).sort((a, b) => a.url() < b.url() ? -1 : 1)) out.push(r.url().replace(/.*n=/, "") + " " + r.resourceType().name() + " " + show(r.initiator()));
return use.lines(out);`, nil},
	},
	"bodies": { // what is text, in which encoding, and how it's looked through
		networkOpened,
		{"bodies", `const out = [], a = use.main().networkAgent();
let i = 0;
for (const type of ["text/plain;charset=iso-8859-1", "text/plain;charset=utf-8", "text/plain", "application/json", "application/octet-stream", "application/octet-stream;charset=utf-8", "text/html", "text/css", "text/javascript", "application/xml", "application/atom+xml", "image/svg+xml", "application/manifest+json", "application/x-www-form-urlencoded", "", "font/woff2", "text/plain;charset=nonsense", "text/plain;charset=shift_jis"]) {
	for (const text of ["one h%E9", "one h%C3%A9", "one h%C3%A9 %C5%82"]) {
		const u = "/say?i=" + (++i) + "&type=" + encodeURIComponent(type) + "&text=" + text;
		await use.main().runtimeAgent().invoke_evaluate({expression: "fetch(" + JSON.stringify(u) + ").then((r) => r.text())", awaitPromise: true});
		const r = await use.until("it", () => use.requests().find((r) => r.url().includes("/say?i=" + i + "&") && r.finished)), id = {requestId: r.backendRequestId()};
		const b = await a.invoke_getResponseBody(id), l = [b.body, b.base64Encoded];
		for (const query of ["one", "\u00e9"]) l.push(...(await a.invoke_searchInResponseBody({...id, query})).result.map((m) => m.lineNumber + ":" + m.lineContent), "|");
		out.push([type, text, "is", r.mimeType, r.charset(), r.resourceSize, ...l].join(" "));
	}
}
return use.lines(out);`, nil},
	},
	"unread": { // a request ends once the page has read its answer
		networkOpened,
		{"unread", `const out = [], main = use.main();
const seen = () => use.requests().filter((r) => r.url().includes("/say?") || r.url().startsWith("data:text/plain")).map((r) => [r.url().match(/i=(\d+)/)?.[1] ?? "data", r.finished, r.failed, r.canceled, r.localizedFailDescription, r.statusCode, r.resourceSize].join(" "));
const u = (i, more) => "/say?i=" + i + "&type=text/plain&" + more;
await main.runtimeAgent().invoke_evaluate({expression: "wait = () => new Promise((r) => setTimeout(r, 200)); 0"});
const run = [
	["never read", "keep1 = await fetch(U)", "text=abc"],
	["never read, nothing in it", "keep2 = await fetch(U)", "text="],
	["never read, 204", "keep3 = await fetch(U)", "status=204"],
	["never read, 404", "keep4 = await fetch(U)", "text=abc&status=404"],
	["HEAD", "keep5 = await fetch(U, {method: 'HEAD'})", "text=abc"],
	["read", "keep6 = await fetch(U); await keep6.text()", "text=abc"],
	["all of it is read, but not the end", "keep8 = await fetch(U); keep8r = keep8.body.getReader(); await keep8r.read()", "text=abc"],
	["canceled", "keep9 = await fetch(U); await wait(); await keep9.body.cancel()", "text=abc"],
	["a copy is read", "keep10 = await fetch(U); keep10c = keep10.clone(); await keep10c.text()", "text=abc"],
	["no-cors", "keep11 = await fetch(U, {mode: 'no-cors'})", "text=abc"],
	["XMLHttpRequest", "await new Promise((r) => { keep12 = new XMLHttpRequest(); keep12.open('GET', U); keep12.onload = r; keep12.send(); })", "text=abc"],
	["given up after the head", "keep13a = new AbortController(); keep13 = await fetch(U, {signal: keep13a.signal}); await wait(); keep13a.abort()", "text=abc"],
	["body looked at", "keep14 = await fetch(U); keep14.body", "text=abc"],
	["much, never read", "keep15 = await fetch(U)", "text=abcdefghij&times=100000"],
	["keepalive", "keep16 = await fetch(U, {keepalive: true})", "text=abc"],
	["never read, may be kept", "keep17 = await fetch(U)", "text=abc&status=200&cached=1"],
	["never read, 404, may be kept", "keep18 = await fetch(U)", "text=abc&status=404&cached=1"],
	["never read, 404, much", "keep19 = await fetch(U)", "text=abcdefghij&times=100000&status=404"],
	["never read, 500", "keep20 = await fetch(U)", "text=abc&status=500"],
	["never read, 299", "keep21 = await fetch(U)", "text=abc&status=299"],
	["never read, may be kept, much", "keep22 = await fetch(U)", "text=abcdefghij&times=100000&status=200&cached=1"],
	["not held", "await fetch(U)", "text=abc"],
	["given up later, then read", "const a = new AbortController(), r = await fetch(U, {signal: a.signal}); await wait(); a.abort(); return r.text().catch((e) => e.name)", "text=abc"],
	["given up later, then read, may be kept", "const a = new AbortController(), r = await fetch(U, {signal: a.signal}); await wait(); a.abort(); return r.text().catch((e) => e.name)", "text=abc&status=200&cached=1"],
	["read, given up later", "const a = new AbortController(), r = await fetch(U, {signal: a.signal}), t = await r.text(); a.abort(); return t", "text=abc"],
	["given up later, a copy is read", "const a = new AbortController(), r = await fetch(U, {signal: a.signal}), c = r.clone(); await wait(); a.abort(); return c.text().catch((e) => e.name)", "text=abc&status=200&cached=1"],
	["given up later, body used", "const a = new AbortController(), r = await fetch(U, {signal: a.signal}); await wait(); a.abort(); return [r.bodyUsed, r.body.locked, await (async () => r.body.getReader().read())().then((v) => v.done, (e) => e.name + ' ' + e.message), r.bodyUsed].join()", "text=abc"],
];
let i = 0;
for (const [what, js, more] of run) {
	const said = await main.runtimeAgent().invoke_evaluate({expression: "(async () => { " + js.replace(/\bU\b/g, JSON.stringify(u(++i, more))) + " })()", awaitPromise: true});
	out.push(i + ": " + what + (js.includes("return") ? ": " + said.result.value : ""));
}
await use.sleep(700);
out.push(...seen());
await main.runtimeAgent().invoke_evaluate({expression: "(async () => { await keep1.text(); await keep8r.read(); await keep14.text(); })()", awaitPromise: true});
await use.sleep(500);
out.push("--- read after all: keep1, keep8, keep14", ...seen());
await main.heapProfilerAgent().invoke_collectGarbage();
await use.sleep(500);
await main.heapProfilerAgent().invoke_collectGarbage();
await use.sleep(500);
out.push("--- after a garbage collection", ...seen());
return use.lines(out);`, nil},
	},
	"views": {
		networkOpened,
		{"views", `const out = [];
for (const r of use.requests().slice(FROM, FROM + 1)) {
	const panel = await use.panel();
	for (const tab of ["preview", "response", "payload", "cookies", "eventSource"]) {
		await panel.selectAndActivateRequest(r, tab);
		for (let i = 0, was, same = 0; i < 60 && same < 5; i++) { // it comes in pieces
			await use.sleep(100);
			const {view} = use.tab(panel), now = view ? use.text(view) : "";
			same = now === was ? same + 1 : 0;
			was = now;
		}
		const {item, id, view} = use.tab(panel);
		const tabs = item && use.all("[role=tab]", item.shadowRoot ?? item).map((t) => use.text(t)).join(",");
		const shown = id?.toLowerCase().includes(tab.toLowerCase()) && view;
		if (tab === "preview") out.push("--- " + r.name() + " [" + tabs + "]");
		let s = shown ? use.text(shown) : "nothing";
		const pictures = shown ? use.all("img", shown).map((i) => i.naturalWidth + "x" + i.naturalHeight).join(",") : "";
		s = s.replace(/(?<=\d\/)20\d\d-[-\dT:.]+Z/g, "TIME").replace(/\d\d:\d\d:\d\d\.\d{3}/g, "TIME").replace(/(000000[0-9A-F]{2})+(?=Base64)/, "");
		out.push(tab + ": " + s.slice(0, 700) + (pictures ? " PICTURE " + pictures : ""));
	}
}
return use.lines(out);`, nil},
	},
	"streams": { // the content of requests that go on
		{"open", `await use.main().pageAgent().invoke_navigate({url: (await use.inPage("location.origin")) + "/stream"});
await use.until("the page", () => use.inPage("location.pathname === '/stream' && document.readyState === 'complete'"));
await use.panel();
await use.calm();
return 1;`, nil},
		{"tab", `const out = [], net = use.main().networkAgent();
const drip = (of, type, ...parts) => "/drip?of=" + of + "&type=" + encodeURIComponent(type) + parts.map((p) => "&part=" + encodeURIComponent(p)).join("");
const kinds = [
	["read", "text/plain", "fetch(URL).then((r) => r.text()); 0"],
	["reader", "text/plain", "(async () => { const r = (await fetch(URL)).body.getReader(); while (!(await r.read()).done); })(); 0"],
	["unread", "text/plain", "fetch(URL); 0"],
	["json", "application/json", "fetch(URL).then((r) => r.text()); 0"],
	["bytes", "application/octet-stream", "fetch(URL).then((r) => r.text()); 0"],
	["bad", "text/plain;charset=windows-1251", "fetch(URL).then((r) => r.text()); 0"],
	["events", "text/event-stream", "globalThis.es = new EventSource(URL); 0"],
	["frame", "text/html", "(() => { const f = document.createElement('iframe'); f.src = URL; document.body.append(f); })(), 0"],
];
const say = (r) => { const e = r.getError?.(); return e ? "error " + e : r.bufferedData !== undefined ? "data " + JSON.stringify(atob(r.bufferedData)) : "body " + JSON.stringify(r.body) + " " + r.base64Encoded; };
for (const [of, type, start] of kinds.slice(FROM, FROM + 1)) {
	const parts = of === "events" ? ["data: one\n\n", "data: two\n\n", "data: three\n\n"] : of === "json" ? ['{"a":1,', '"b":2,', '"c":3}'] : ["/* one */\n", "/* two \u0436 */\n", "/* three */\n"];
	for (const raw of [false, true]) {
		const name = of + (raw ? "-raw" : "");
		await use.inPage(start.replace("URL", JSON.stringify(drip(name, type, ...parts))));
		const r = await use.until(name, () => use.requests().find((r) => r.url().includes("of=" + name + "&")));
		await use.sleep(700);
		const id = r.backendRequestId(), panel = await use.panel(), l = ["status " + r.statusCode];
		const text = async () => { let was, t; for (let i = 0; i < 12; i++) { await use.sleep(150); const {id, view} = use.tab(panel); t = id + ": " + (view ? use.text(view) : "nothing").replace(/ReplaceReplace all$/, "").replace(/(000000[0-9A-F]{2})+(?=Base64)/, ""); if (t === was && i > 3) break; was = t; } return t.slice(0, 300); };
		if (raw) l.push(say(await net.invoke_getResponseBody({requestId: id})), say(await net.invoke_streamResourceContent({requestId: id})));
		else {
			for (let i = 0; i < 20 && panel.networkItemView?.request() !== r; i++) { await use.sleep(100); await panel.selectAndActivateRequest(r, "response"); }
			l.push(await text());
		}
		await use.inPage("fetch('/drip/on?of=" + name + "').then(() => 1)"); await use.sleep(200);
		l.push(raw ? say(await net.invoke_streamResourceContent({requestId: id})) : await text());
		await use.inPage("fetch('/drip/on?of=" + name + "').then(() => 1)"); await use.sleep(200);
		if (!raw) l.push(await text());
		await use.inPage("globalThis.es?.close(); fetch('/drip/on?of=" + name + "').then(() => 1)"); await use.sleep(300);
		for (let i = 0; i < 50 && !r.finished; i++) await use.sleep(100);
		l.push("finished " + r.finished + " " + r.failed + " " + r.canceled);
		if (raw) l.push(say(await net.invoke_getResponseBody({requestId: id})), say(await net.invoke_streamResourceContent({requestId: id})));
		else l.push(await text());
		out.push("--- " + name, ...l.map((s) => "  " + s));
	}
}
if (FROM === 0) out.push(say(await net.invoke_streamResourceContent({requestId: "none"})));
return use.lines(out);`, nil},
	},
	"begun": { // what is known of files that are still coming
		{"open", `await use.main().pageAgent().invoke_navigate({url: (await use.inPage("location.origin")) + "/stream"});
await use.until("the page", () => use.inPage("location.pathname === '/stream' && document.readyState === 'complete'"));
await use.panel();
await use.calm();
return 1;`, nil},
		{"kind", `const out = [];
const kinds = [
	["sheet", "text/css", "(() => { const f = document.createElement('link'); f.rel = 'stylesheet'; f.href = URL; document.head.append(f); })(), 0"],
	["script", "text/javascript", "(() => { const f = document.createElement('script'); f.src = URL; document.body.append(f); })(), 0"],
	["module", "text/javascript", "(() => { const f = document.createElement('script'); f.type = 'module'; f.src = URL; document.body.append(f); })(), 0"],
	["picture", "image/svg+xml", "(() => { const f = new Image(); f.src = URL; document.body.append(f); })(), 0"],
	["font", "font/woff2", "(() => { const f = new FontFace('mine', 'url(' + URL + ')'); f.load().catch(() => 0); })(), 0"],
	["xhr", "application/json", "(() => { const x = new XMLHttpRequest(); x.open('GET', URL); x.send(); })(), 0"],
	["preload", "text/css", "(() => { const f = document.createElement('link'); f.rel = 'preload'; f.as = 'style'; f.href = URL; document.head.append(f); })(), 0"],
	["prefetch", "text/css", "(() => { const f = document.createElement('link'); f.rel = 'prefetch'; f.href = URL; document.head.append(f); })(), 0"],
];
for (const [of, type, start] of kinds) {
	const parts = of === "picture" ? ["<svg xmlns='http://www.w3.org/2000/svg'", " width='10'", " height='10'></svg>"] : ["/* one */\n", "/* two */\n", "/* three */\n"];
	await use.inPage(start.replace("URL", JSON.stringify("/drip?of=" + of + "&type=" + encodeURIComponent(type) + parts.map((p) => "&part=" + encodeURIComponent(p)).join(""))));
	const r = await use.until(of, () => use.requests().find((r) => r.url().includes("of=" + of + "&")));
	const say = () => [r.statusCode, r.mimeType, r.resourceType().name(), r.resourceSize, r.transferSize > 0, r.responseReceivedTime > 0, r.finished].join(" ");
	out.push("--- " + of);
	for (let i = 0; i < 4; i++) {
		await use.sleep(600);
		for (let j = 0; i === 3 && j < 50 && !r.finished; j++) await use.sleep(100);
		out.push("  " + say());
		if (i < 3) await use.inPage("fetch('/drip/on?of=" + of + "').then(() => 1)");
	}
}
return use.lines(out);`, nil},
	},
	"overrides": {
		{"folder", `const m = use.Persistence.IsolatedFileSystemManager.IsolatedFileSystemManager.instance();
await m.waitForFileSystems();
if (!use.folders().length) await m.addFileSystem("overrides");
const p = use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance();
await use.until("the project", () => p.project());
use.overriding().set(true);
await use.until("active", () => p.active());
return use.folders().length;`, nil},
		{"contents", `const p = use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance(), w = use.Workspace.Workspace.WorkspaceImpl.instance();
for (const [end, from, to] of [["/site.js?v=1", "original", "overridden"], ["/site.css", "1, 2, 3", "9, 9, 9"]]) {
	const u = await use.until(end, () => w.uiSourceCodes().find((u) => u.url().endsWith(end) && u.project().type() === "network"));
	await u.requestContentData();
	await p.saveUISourceCodeForOverrides(u);
	const mine = await use.until("the file of " + end, () => p.project().uiSourceCodes().find((f) => f.url().includes(end.slice(1, 6)) && f.url().includes(end.includes("js") ? ".js" : ".css")));
	const text = (await mine.requestContentData()).text;
	mine.setWorkingCopy(text.replace(from, to));
	await mine.commitWorkingCopy();
}
await use.sleep(500);
await use.reload();
return use.requests().map((r) => [r.name(), r.statusCode, r.hasOverriddenContent, r.wasIntercepted()]);`, nil},
		{"headers", `const p = use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance();
const r = use.requests().find((r) => r.url().endsWith("site.css"));
const u = p.getHeadersUISourceCodeFromUrl(r.url()) ?? await p.getOrCreateHeadersUISourceCodeFromUrl(r.url());
u.setWorkingCopy(JSON.stringify([{applyTo: "site.css", headers: [{name: "x-from", value: "tools"}, {name: "x-new", value: "1"}]}, {applyTo: "*", headers: [{name: "x-all", value: "2"}]}], null, 2));
await u.commitWorkingCopy();
await use.sleep(500);
await use.reload();
return use.requests().map((r) => [r.name(), r.hasOverriddenHeaders(), r.responseHeaders.map((h) => h.name.toLowerCase() + "=" + h.value).filter((h) => h.startsWith("x-")).sort()]).sort((a, b) => a[0] < b[0] ? -1 : 1);`, nil},
		{"page", `return use.inPage("said + ' ' + getComputedStyle(h).color");`, nil},
		{"search", `const {SearchConfig} = (await use.at("models/workspace/workspace.js")).SearchConfig;
const p = use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance().project();
const progress = new use.Common.Progress.Progress();
p.indexContent(progress);
await use.until("the index", () => progress.done);
const look = async (query, regex) => { const m = await p.findFilesMatchingSearchRequest(new SearchConfig(query, true, regex), [...p.uiSourceCodes()], new use.Common.Progress.Progress()); return [...m].map(([u, l]) => [u.name(), l?.length]).sort(); };
return [await look("OVERRIDDEN", false), await look("BEFORE all", false), await look("be.ore", true), await look("no such words", false)];`, nil},
		{"outside", `const u = await use.until("the new file", () => use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance().project().uiSourceCodes().find((u) => u.name() === "new.txt"));
return (await u.requestContentData()).text;`, func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("from outside"), 0o600); err != nil {
				panic(err)
			}
		}},
		{"gone", `await use.until("the end of the file", () => !use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance().project().uiSourceCodes().some((u) => u.name() === "new.txt"));
return true;`, func(dir string) { _ = os.Remove(filepath.Join(dir, "new.txt")) }},
		{"off", `use.overriding().set(false);
await use.sleep(500);
await use.reload();
return [await use.inPage("said + ' ' + getComputedStyle(h).color"), use.requests().map((r) => [r.name(), r.hasOverriddenHeaders()])];`, nil},
		{"removed", `const m = use.Persistence.IsolatedFileSystemManager.IsolatedFileSystemManager.instance();
m.removeFileSystem(use.folders()[0]);
await use.until("removed", () => !use.folders().length);
return !use.Persistence.NetworkPersistenceManager.NetworkPersistenceManager.instance().project();`, nil},
	},
}

// without gives the first line of a, and those that b doesn't have, or the first that is elsewhere there.
func without(a, b string) string {
	had := map[string]bool{}
	for l := range strings.Lines(b) {
		had[l] = true
	}
	var out strings.Builder
	for l := range strings.Lines(a) {
		if out.Len() == 0 || !had[l] {
			out.WriteString(l)
		}
	}
	if of := strings.Split(b, "\n"); a != b && strings.Count(out.String(), "\n") < 2 {
		for i, l := range strings.Split(a, "\n") {
			if i >= len(of) || of[i] != l {
				fmt.Fprintf(&out, "line %d: %q\n", i, l)
				break
			}
		}
	}
	return out.String()
}

type networkBrowser interface{ inTools(js string) string }

// TestNetworkUse uses the Network panel as a web developer does, and compares with
// testdata/toolsnetwork, what the tools of Chromium 162 said and did on the same page.
// DEVTOOLS_CHROMIUM names that browser, to ask it again.
func TestNetworkUse(t *testing.T) {
	for name, steps := range networkSteps {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(networkPages))
			t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() }) // some answers aren't read
			host := strings.TrimPrefix(srv.URL, "http://")
			_, port, _ := strings.Cut(host, ":")
			plain := func(s string) string {
				s = regexp.MustCompile(`127\.0\.0\.1(:|%3a|%3A)`+port).ReplaceAllString(s, "HOST")
				s = regexp.MustCompile(`\w{3}, \d\d \w{3} \d{4} [\d:]{8} GMT`).ReplaceAllString(s, "DATE")
				return strings.ReplaceAll(s, "HeadlessChrome", "Chrome")
			}
			run := func(b networkBrowser, dir string) string {
				var out strings.Builder
				b.inTools("(async () => { " + networkUse + "; return 1 })()")
				steps := steps
				if last := steps[len(steps)-1]; last.name == "views" || last.name == "tab" { // one request in a step
					steps = steps[: len(steps)-1 : len(steps)-1]
					for i := range map[string]int{"views": 22, "tab": 8}[last.name] {
						steps = append(steps, networkStep{last.name, strings.ReplaceAll(last.script, "FROM", strconv.Itoa(i)), nil})
					}
				}
				for _, s := range steps {
					if s.before != nil {
						s.before(dir)
					}
					start := time.Now()
					got := b.inTools("(async () => { try { " + s.script + " } catch (e) { return 'FAILED ' + e + e.stack } })()")
					t.Logf("%s: %v", s.name, time.Since(start).Round(time.Millisecond))
					var text string
					if json.Unmarshal([]byte(got), &text) == nil && strings.HasPrefix(text, "\n") {
						got = text[1:]
					}
					fmt.Fprintf(&out, "== %s\n%s\n", s.name, plain(got))
				}
				_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() {
						return err
					}
					text, err := os.ReadFile(path)
					at, _ := filepath.Rel(dir, path)
					fmt.Fprintf(&out, "== file %s\n%s\n", plain(filepath.ToSlash(at)), plain(string(text)))
					return err
				})
				return strings.ReplaceAll(out.String(), "\r", "")
			}
			folder := func() string {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("here before all\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				return dir
			}
			file := "testdata/toolsnetwork/" + name + ".txt"
			if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
				dir := folder()
				c := openChromiumTools(t, chromium, srv.URL+"/", func(profile string) {
					b, _ := json.Marshal(map[string]any{"devtools": map[string]any{"file_system_paths": map[string]string{dir: "overrides"}}})
					if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(profile, "Default", "Preferences"), b, 0o600); err != nil {
						t.Fatal(err)
					}
				})
				c.open()
				text := run(c, dir)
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
			dir := folder()
			r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/", func(o *Options) {
				o.ChooseFolder = func(context.Context) (string, error) { return dir, nil }
				o.OpenFolder = func(path string) (devtools.Folder, error) {
					return hostdir.OpenFolder(path)
				}
			})
			g := &gomiumTools{t: t, r: r}
			g.open()
			g.each = func() { // the person allows it
				if q := r.win.tab().asked.shown; q != nil && q.folder == dir {
					r.win.tab().answer("allow")
				}
			}
			got := strings.Split(run(g, dir), "\n== ")
			for i, w := range strings.Split(strings.ReplaceAll(string(want), "\r", ""), "\n== ") {
				if one := append(got, make([]string, i+1)...)[i]; one != w {
					t.Errorf("--- got\n%s\n--- in Chromium\n%s", without(one, w), without(w, one))
				}
			}
		})
	}
}

// TestFolderQuestion chooses a folder for the developer tools, and the person says no,
// then yes. Only then can the tools read it.
func TestFolderQuestion(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my overrides")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	opened := 0
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>x</title>", func(o *Options) {
		o.ChooseFolder = func(context.Context) (string, error) { return dir, nil }
		o.OpenFolder = func(path string) (devtools.Folder, error) {
			opened++
			return hostdir.OpenFolder(path)
		}
	})
	g := &gomiumTools{t: t, r: r}
	g.open()
	g.inTools("(async () => { " + networkUse + "; return 1 })()")
	for i, c := range []struct{ button, want string }{{"Cancel", "0"}, {"Allow", "1"}} {
		pressed := false
		g.each = func() {
			tab := r.win.tab()
			at, ok := tab.asked.at[c.button]
			if tab.asked.shown == nil || !ok || pressed {
				return
			}
			if opened > 0 {
				t.Error("open before the answer")
			}
			if tab.asked.since.IsZero() || r.now.Sub(tab.asked.since) < 2*questionReady {
				return
			}
			pressed = true
			if name := os.Getenv("SHOTS"); name != "" && i == 0 {
				f, err := os.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				_ = png.Encode(f, shot(t, r.win, "folder", image.Pt(1264, 892)))
				_ = f.Close()
			}
			p := at.Min.Add(at.Size().Div(2))
			r.click(float32(p.X), float32(p.Y)+float32(stripH))
		}
		got := g.inTools(`(async () => { const m = use.Persistence.IsolatedFileSystemManager.IsolatedFileSystemManager.instance();
			await m.waitForFileSystems(); await m.addFileSystem("overrides").catch(() => 0); return use.folders().length })()`)
		if got != c.want || !pressed || opened != i {
			t.Errorf("%s: %s folders, pressed %v, opened %d times", c.button, got, pressed, opened)
		}
	}
}
