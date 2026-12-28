package gomiumgio

import "testing"

// sourcesUse is what a web developer does in the Sources panel, on top of networkUse.
const sourcesUse = `
const [Sources, Breakpoints, Search, Snippets] = await Promise.all(["panels/sources/sources.js", "models/breakpoints/breakpoints.js", "panels/search/search.js", "panels/snippets/snippets.js"].map(use.at));
const panel = Sources.SourcesPanel.SourcesPanel.instance(), view = panel.sourcesView(), workspace = use.Workspace.Workspace.WorkspaceImpl.instance();
const dbg = use.main().model(use.SDK.DebuggerModel.DebuggerModel), points = Breakpoints.BreakpointManager.BreakpointManager.instance();
const out = [];
const act = async (id) => { const a = use.UI.ActionRegistry.ActionRegistry.instance().getAction(id); const r = await a.execute(); await use.sleep(150); return r; };
const file = (name) => use.until(name, () => workspace.uiSourceCodes().find((u) => u.project().type() !== "debugger" && u.url().endsWith(name)));
const open = async (name, line, column) => { const u = typeof name === "string" ? await file(name) : name; await panel.showUILocation(u.uiLocation(line ?? 0, column)); await use.until("its editor", () => view.currentSourceFrame()?.textEditor?.state.doc.length > 0 && view.currentSourceFrame().loaded); await use.sleep(200); return view.currentSourceFrame(); };
const frame = () => view.currentSourceFrame();
const plugin = () => frame().plugins.find((p) => p.toggleBreakpoint);
const lineOf = (n) => frame().textEditor.state.doc.line(n + 1);
const doc = () => frame().textEditor.state.doc.toString();
const at = () => { const s = frame().textEditor.state, h = s.selection.main; const l = s.doc.lineAt(h.head); return (l.number - 1) + ":" + (h.head - l.from) + (h.empty ? "" : " selected " + JSON.stringify(s.sliceDoc(h.from, h.to))); };
const tabs = () => use.all(".tabbed-pane-header-tab", view.element).map((e) => (e.classList.contains("selected") ? ">" : "") + use.text(e)).join(" | ").replace(/VM\d+/g, "VM");
const marks = () => use.all(".cm-breakpoint", frame().textEditor.element ?? frame().element).map((e) => e.className.replace(/cm-gutterElement|cm-breakpoint(?!-)/g, "").trim() + " " + use.text(e)).join(", ");
const inside = (q, w) => use.all(q, w.element.shadowRoot ?? w.element);
const active = () => { let e = document.activeElement; while (e?.shadowRoot?.activeElement) e = e.shadowRoot.activeElement; return e; };
const press = async (key, o = {}, to) => { const e = new KeyboardEvent("keydown", {key, code: o.code ?? key, keyCode: o.keyCode ?? 0, bubbles: true, cancelable: true, composed: true, ...o}); (to ?? active() ?? document.body).dispatchEvent(e); await use.sleep(120); return e.defaultPrevented; };
const list = () => points.allBreakpointLocations().map((l) => l.uiLocation.uiSourceCode.name() + ":" + l.uiLocation.lineNumber + ":" + l.uiLocation.columnNumber + (l.breakpoint.enabled() ? "" : " off") + " " + JSON.stringify(l.breakpoint.condition()) + (l.breakpoint.isLogpoint() ? " log" : "")).join(", ");
const clear = async () => { for (const l of points.allBreakpointLocations()) await l.breakpoint.remove(false); await use.sleep(150); };
const start = (script) => { void use.main().runtimeAgent().invoke_evaluate({expression: "setTimeout(() => { " + script + " }, 0); 0"}); };
const paused = async () => { for (let i = 0; i < 40 && !dbg.debuggerPausedDetails(); i++) await use.sleep(50); await use.sleep(300); const d = dbg.debuggerPausedDetails(); return d ? d.reason + " at " + d.callFrames.map((f) => (f.functionName || "(anonymous)") + ":" + f.location().lineNumber + ":" + f.location().columnNumber).join(" < ") : "not paused"; };
const go = async (id) => { const was = dbg.debuggerPausedDetails(); await act(id); for (let i = 0; i < 20 && dbg.debuggerPausedDetails() === was; i++) await use.sleep(50); await use.sleep(200); };
const resume = async () => { while (dbg.debuggerPausedDetails()) await go("debugger.toggle-pause"); };
const pane = (name) => use.text(use.all(name)[0] ?? document.createElement("i"));
const messages = () => use.SDK.ConsoleModel.ConsoleModel.allMessagesUnordered(use.SDK.TargetManager.TargetManager.instance()).filter((m) => !/favicon|handler took/.test(m.messageText + m.url)).map((m) => m.level + " " + m.type + " " + m.messageText + " @" + (m.url ?? "").replace(/^.*\//, "") + ":" + m.line + ":" + m.column);
await use.UI.ViewManager.ViewManager.instance().showView("sources"); await resume(); await clear(); const closeAll = async () => { for (const u of workspace.uiSourceCodes()) if (u.isDirty()) u.resetWorkingCopy(); const E = Sources.TabbedEditorContainer.TabbedEditorContainer; await use.until("no tabs", async () => { if (tabs()) { use.all("*", view.element).map((e) => use.UI.Widget.Widget.get(e)).find((w) => w instanceof E)?.closeAllFiles(); await use.sleep(100); } return !tabs(); }); };
await closeAll();
`

var sourcesPages = map[string]string{
	"/": `<!doctype html><html><head><title>Sources</title><link rel=icon href="data:,"><link rel=stylesheet href=/look.css><script src=/lib/helper.js></script><script src=/app.js></script><script src=/small.min.js></script></head>
<body><p id=p>Text</p><script>
var bench = () => 0;
function inline(a) {
  return add(a, 1);
}
</script></body></html>`,
	"/look.css": "p { color: red; margin: 0 }\n\n#p.big { font-size: 20px }\n",
	"/app.js": `// The needle is here once.
var total = 0;
function add(a, b) {
  const sum = a + b;
  total += sum;
  return sum;
}
function loop(n) {
  let last = "";
  for (let i = 0; i < n; i++) {
    last = "item " + i;
    helper(() => add(i, 2));
  }
  return last;
}
class Shape {
  #side = 2;
  constructor(name) { this.name = name; }
  get area() { return this.#side ** 2; }
  grow(by) { this.#side += by; return this; }
}
const shape = new Shape("Needle square");
async function later() {
  await null;
  const got = add(3, 4);
  return got;
}
`,
	"/lib/helper.js": "function helper(fn) {\n  const kept = 'needle';\n  return fn(kept);\n}\nfunction fails() {\n  throw new TypeError('needle failed');\n}\n",
	"/small.min.js":  `var small=function(a,b){if(a){return b?{x:a,y:[1,2,3]}:null}for(var i=0;i<3;i++)a+=i;return a},deep={one:{two:function(){return small(1,2)}}};function mini(q){var r=small(q,1);return r}`,
}

var sourcesSteps = map[string][]networkStep{
	"files": {
		{"open", `await open("app.js", 3, 8); out.push(tabs(), at(), "lines " + frame().textEditor.state.doc.lines, use.text(use.all(".source-frame-toolbar, devtools-toolbar", view.element).at(-1) ?? view.element));
await open("look.css"); await open("lib/helper.js", 1); out.push(tabs(), at());
await act("sources.previous-editor-tab"); out.push(tabs()); await act("sources.next-editor-tab"); out.push(tabs());
await act("sources.jump-to-previous-location"); out.push(tabs(), at()); await act("sources.close-editor-tab"); out.push(tabs()); await act("sources.close-all"); out.push("[" + tabs() + "]");`, nil},
		{"tree", `await open("app.js"); const nav = use.all(".navigator-file-tree-item, .navigator-domain-tree-item, .navigator-folder-tree-item, .navigator-frame-tree-item, .navigator-sm-folder-tree-item", panel.element); out.push(...nav.map((e) => (e.classList.contains("selected") ? "> " : "- ") + e.className.replace(/ ?(selected|parent|expanded|force-white-icons|navigator-)/g, "").trim() + " " + use.text(e)));`, nil},
		{"quick open", `const Quick = await use.at("ui/legacy/components/quick_open/quick_open.js"); const ask = async (what, more) => { Quick.QuickOpen.QuickOpenImpl.show(what); await use.sleep(300); const box = use.all("[class*=filtered-list], .filtered-list-widget")[0]; const items = use.all(".filtered-list-widget-item, [role=option]"); out.push("--- " + what, ...items.slice(0, 12).map((e) => (e.ariaSelected === "true" || e.classList.contains("selected") ? "> " : "- ") + use.text(e))); if (more) { await press("Enter", {keyCode: 13}); await use.sleep(300); out.push(tabs(), frame() ? at() : ""); } else { await press("Escape", {keyCode: 27}); } await use.sleep(150); };
await ask("app", true); await ask("hlp"); await ask("sma"); await ask("app.js:12:5", true); await ask(":9", true); await ask("@"); await ask("@gro", true); await ask("nothing like it"); await open("look.css"); await ask("@");`, nil},
		{"search in all files", `const S = Sources.SearchSourcesView.SearchSourcesView; await use.UI.ViewManager.ViewManager.instance().showView("sources.search-sources-tab"); const find = async (q, ignore, regex) => { const v = use.UI.ViewManager.ViewManager.instance().materializedWidget?.("sources.search-sources-tab") ?? await use.UI.ViewManager.ViewManager.instance().view("sources.search-sources-tab").widget(); const input = inside("input.search-toolbar-input", v)[0];
const set = async (c, on) => { const b = inside(c, v)[0]; if (Boolean(b.toggled) !== on) { b.click(); await use.sleep(60); } }; await set("devtools-button.regex-button", !!regex); await set("devtools-button.match-case-button", !ignore);
input.value = q; input.dispatchEvent(new InputEvent("input", {bubbles: true, composed: true})); await use.sleep(60); await press("Enter", {keyCode: 13}, input); await use.sleep(700);
out.push("--- " + q + (ignore ? " i" : "") + (regex ? " regex" : ""), ...inside(".search-message", v).map(use.text).filter(Boolean), ...inside("li[role=treeitem]", v).map((e) => "- " + use.text(e).replace(/VM\d+/g, "VM"))); };
await find("needle", true); await find("needle", false); await find("function \\w+\\(a", true, true); await find("nowhere to be found", true); await find("color: red", true); await find("needle file:helper", true); await find("needle -file:helper", true);`, nil},
		{"find in the file", `const f = await open("app.js"), SC = use.UI.SearchableView.SearchConfig; for (const [q, c, r] of [["add", false, false], ["needle", true, false], ["\\bi\\b", false, true], ["zzz", false, false]]) { f.performSearch(new SC(q, c, false, r), true, false); await use.sleep(250); const l = [at()]; for (let i = 0; i < 3; i++) { f.jumpToNextSearchResult(); await use.sleep(60); l.push(at()); } f.jumpToPreviousSearchResult(); await use.sleep(60); l.push("back " + at()); out.push(q + ": " + f.searchResults?.length + " " + l.join(", ")); }
f.performSearch(new SC("sum", false, false, false), true, false); await use.sleep(200); f.replaceSelectionWith(new SC("sum", false, false, false), "all_"); await use.sleep(100); out.push(doc().slice(60, 170)); f.replaceAllWith(new SC("total", false, false, false), "count"); await use.sleep(100); out.push(doc().slice(0, 170), "dirty " + f.uiSourceCode().isDirty()); f.uiSourceCode().resetWorkingCopy(); await use.sleep(100); out.push("dirty " + f.uiSourceCode().isDirty());`, nil},
	},
	"edit": {
		{"pretty print", `const f = await open("small.min.js"); out.push("pretty " + f.pretty, doc()); await f.setPretty(true); await use.sleep(300); out.push("pretty " + f.pretty, doc()); const l = f.editorLocationToUILocation(4, 8); out.push(JSON.stringify(l), JSON.stringify(f.uiLocationToEditorLocation(0, 60)), use.all(".cm-lineNumbers .cm-gutterElement", f.element).slice(0, 8).map(use.text).join(" "));
await f.setPretty(false); await use.sleep(200); out.push("pretty " + f.pretty + " " + doc().length); const g = await open("look.css"); await g.setPretty(true); await use.sleep(200); out.push(doc());`, nil},
		{"edit and save", `const f = await open("app.js"), e = f.textEditor; const from = doc().indexOf("a + b"); e.editor.dispatch({changes: {from, to: from + 5, insert: "a * b"}, userEvent: "input.type"}); await use.sleep(150); out.push("dirty " + f.uiSourceCode().isDirty(), tabs(), String(await use.inPage("add(3, 4)")));
await act("sources.save"); await use.sleep(500); out.push("dirty " + f.uiSourceCode().isDirty(), tabs(), String(await use.inPage("add(3, 4)")), String(await use.inPage("String(add)")));
const b = doc().indexOf("a * b"); e.editor.dispatch({changes: {from: b, to: b + 5, insert: "a * * b"}, userEvent: "input.type"}); await act("sources.save"); await use.sleep(500); out.push("dirty " + f.uiSourceCode().isDirty(), String(await use.inPage("add(3, 4)")), ...[...f.uiSourceCode().messages()].map((m) => m.level() + " " + m.text() + " " + m.lineNumber() + ":" + m.columnNumber()));
const g = await open("look.css"); const c = doc().indexOf("red"); g.textEditor.editor.dispatch({changes: {from: c, to: c + 3, insert: "rgb(1, 2, 3)"}, userEvent: "input.type"}); await use.sleep(500); out.push(await use.inPage("getComputedStyle(document.querySelector('#p')).color"), "dirty " + g.uiSourceCode().isDirty()); await act("sources.save"); await use.sleep(300); out.push("dirty " + g.uiSourceCode().isDirty(), await use.inPage("getComputedStyle(document.querySelector('#p')).color"));
const h = await open(await file("/")); out.push("page can be edited " + h.textEditor.state.facet((await use.at("third_party/codemirror.next/codemirror.next.js")).EditorView.editable) + " " + h.textEditor.state.readOnly);`, nil},
		{"snippets", `const p = Snippets.ScriptSnippetFileSystem.findSnippetsProject(); for (const u of [...p.uiSourceCodes()]) p.deleteFile(u); await use.sleep(200); const u = await p.createFile("", null, ""); await use.sleep(200); out.push(u.name()); u.setWorkingCopy("const mine = add(20, 1);\nconsole.log('from a snippet', mine);\nmine + 1"); u.commitWorkingCopy(); await use.sleep(200); await open(u); out.push(tabs()); await act("debugger.run-snippet"); await use.sleep(500); out.push(...messages());
await u.rename("Named one"); await use.sleep(200); out.push(p.uiSourceCodes().map((x) => x.name() + " " + x.url()).join(), tabs()); u.setWorkingCopy("fails()"); await Snippets.ScriptSnippetFileSystem.evaluateScriptSnippet(u); await use.sleep(400); out.push(...messages().slice(-2)); p.deleteFile(u); await use.sleep(200); out.push("left " + p.uiSourceCodes().length + " " + tabs());`, nil},
	},
	"stops": {
		{"breakpoints", `await open("app.js"); for (const n of [3, 9, 11, 0, 17]) { await plugin().toggleBreakpoint(lineOf(n), false); await use.sleep(200); } out.push(marks(), list()); start("loop(2)"); out.push(await paused(), marks()); await go("debugger.step-over"); out.push(await paused()); await resume(); await plugin().toggleBreakpoint(lineOf(3), true); await use.sleep(150); out.push(list(), marks()); await plugin().toggleBreakpoint(lineOf(9), false); await use.sleep(150); out.push(list()); await clear(); out.push("[" + list() + "] [" + marks() + "]");`, nil},
		{"conditions", `await open("app.js"); const write = async (n, text, log, key = "Enter") => { plugin().editBreakpointCondition({line: lineOf(n), breakpoint: plugin().lineBreakpoints(lineOf(n))[0] ?? null, location: null, isLogpoint: log}); await use.sleep(300); const d = plugin().activeBreakpointDialog, e = inside("devtools-text-editor", d)[0]; out.push(use.text(d.element.shadowRoot ?? d.element).slice(0, 120)); e.editor.dispatch({changes: {from: 0, to: e.state.doc.length, insert: text}}); e.editor.focus(); await press(key, {keyCode: key === "Enter" ? 13 : 27}); await use.sleep(300); };
await write(10, "i === 2", false); out.push(list(), marks()); start("loop(4)"); out.push(await paused(), String(await use.until("i", async () => (await dbg.selectedCallFrame().evaluate({expression: "i", silent: true})).object?.value))); await resume(); await clear();
await write(4, "'sum', sum, {total}", true); out.push(list(), marks()); start("loop(3)"); out.push(await paused(), ...messages()); await write(4, "never", true, "Escape"); out.push(list()); await clear(); await write(3, "nothing.here", false); start("add(1, 1)"); out.push(await paused(), ...messages().slice(-1)); await resume(); await clear();`, nil},
		{"steps", `await open("app.js"); await plugin().toggleBreakpoint(lineOf(11), false); await use.sleep(200); start("loop(1)"); out.push(await paused()); for (const s of ["step-into", "step-over", "step-into", "step-over", "step-over", "step-out", "step-out"]) { await go("debugger." + s); out.push(s + " " + await paused() + " " + (frame() ? tabs() + " " + at() : "")); } await resume(); await clear();
await open("app.js"); await plugin().toggleBreakpoint(lineOf(24), false); await use.sleep(150); start("later()"); out.push(await paused()); for (const s of ["step-over", "step-over"]) { await go("debugger." + s); out.push(s + " " + await paused()); } await resume(); await clear();`, nil},
		{"side", `await open("app.js"); await plugin().toggleBreakpoint(lineOf(4), false); await use.sleep(200); const W = Sources.WatchExpressionsSidebarPane.WatchExpressionsSidebarPane.instance(); const VM = use.UI.ViewManager.ViewManager.instance(); await VM.showView("sources.watch"); for (const [n, from, to] of [[3, 14, 19], [4, 11, 14], [8, 6, 10], [24, 14, 23]]) { const l = lineOf(n); frame().textEditor.editor.dispatch({selection: {anchor: l.from + from, head: l.from + to}}); use.UI.Context.Context.instance().setFlavor(Sources.UISourceCodeFrame.UISourceCodeFrame, frame()); W.handleAction(null, "sources.add-to-watch"); await use.sleep(200); await VM.showView("sources.watch"); } start("loop(1)"); out.push(await paused());
for (const v of ["sources.scope-chain", "sources.callstack", "sources.js-breakpoints", "sources.watch"]) { await VM.showView(v); await use.sleep(300); const w = await VM.view(v).widget(); out.push("--- " + v, ...inside("li[role=treeitem], .call-frame-item, .breakpoint-item, summary, .watch-expression-header", w).map((e) => "- " + use.text(e).replace(/VM\d+/g, "VM")).filter((l, i) => i < 24)); }
const C = Sources.CallStackSidebarPane; const items = use.all(".call-frame-item"); items[2]?.click(); await use.sleep(300); out.push(tabs(), at(), dbg.selectedCallFrame().functionName); await act("debugger.previous-call-frame"); out.push(dbg.selectedCallFrame().functionName); out.push(use.all(".cm-variableValues, .cm-variableValue", frame().element).map(use.text).join(" | ")); await resume(); await clear();`, nil},
		{"ignored", `const L = use.Workspace.IgnoreListManager.IgnoreListManager.instance(); const u = await file("lib/helper.js"); await open("app.js"); await plugin().toggleBreakpoint(lineOf(11), false); await plugin().toggleBreakpoint(lineOf(3), false); await use.sleep(150); try { L.ignoreListUISourceCode ? L.ignoreListUISourceCode(u) : L.ignoreListURL(u.url()); await use.sleep(200); out.push("ignored " + L.isUserIgnoreListedURL(u.url())); start("loop(1)"); out.push(await paused()); await go("debugger.step-into"); out.push(await paused()); await use.sleep(300);
await use.UI.ViewManager.ViewManager.instance().showView("sources.callstack"); await use.sleep(200); out.push(...use.all(".call-frame-item, .ignore-listed-message", document.body).filter((e) => e.checkVisibility()).map((e) => "- " + use.text(e).replace(/VM\d+/g, "VM"))); await resume(); await clear(); const h = await open("lib/helper.js"); out.push(...use.all("devtools-infobar, .infobar", panel.element).map(use.text)); await plugin().toggleBreakpoint(lineOf(5), false); } finally { L.unIgnoreListUISourceCode ? L.unIgnoreListUISourceCode(u) : L.unIgnoreListURL(u.url()); } await clear(); out.push("ignored " + L.isUserIgnoreListedURL(u.url()));`, nil},
		{"exceptions", `const S = use.Common.Settings.Settings.instance(), M = use.SDK.SDKSettings; const un = S.resolve(M.pauseOnUncaughtExceptionSettingDescriptor), ca = S.resolve(M.pauseOnCaughtExceptionSettingDescriptor); try { un.set(true); await use.sleep(150); start("fails()"); out.push("uncaught " + await paused()); await use.sleep(200); out.push(use.all(".status-main, .status-sub").map(use.text).join(" / "), tabs(), at()); await resume(); start("try { fails() } catch {}"); out.push("caught " + await paused()); await resume(); ca.set(true); await use.sleep(150); start("try { fails() } catch {}"); out.push("caught " + await paused()); await resume(); } finally { un.set(false); ca.set(false); }
await act("debugger.toggle-breakpoints-active"); await open("app.js"); start("debugger; add(1, 2)"); out.push("off " + await paused()); await resume(); await act("debugger.toggle-breakpoints-active"); start("debugger; add(1, 2)"); out.push("on " + await paused()); await resume();`, nil},
	},
}

// TestSourcesUse uses the Sources panel as a web developer does, and compares with
// testdata/toolssources, what the tools of Chromium 162 said and did on the same page.
func TestSourcesUse(t *testing.T) {
	groups := map[string][]networkStep{}
	for name, steps := range sourcesSteps {
		for _, s := range steps {
			s.script += "\nawait closeAll();" // files that come again after a reload may do so in another order
			groups[name] = append(groups[name], s)
		}
	}
	useTools(t, "toolssources", sourcesUse, sourcesPages, groups)
}
