package gomiumgio

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// elementsUse is what a web developer does in the Elements panel, on top of networkUse.
const elementsUse = `
const Elements = await use.at("panels/elements/elements.js"), panel = Elements.ElementsPanel.ElementsPanel.instance();
const tree = panel.getDOMTreeWidgetForTesting(), dom = use.main().model(use.SDK.DOMModel.DOMModel);
const node = async (q) => { const d = await dom.requestDocument(); return dom.nodeForId(await dom.querySelector(d.id, q)); };
const rows = () => use.all("li[role=treeitem]", tree.element);
const row = (n, closing) => rows().filter((e) => e.dataset.backendNodeId === String(n.backendNodeId()))[closing ? 1 : 0];
const calm = async () => { for (let was = "", same = 0, i = 0; same < 5 && i < 100; i++) { await use.sleep(40); const now = shown(); same = now === was ? same + 1 : 0; was = now; } };
const shown = () => rows().filter((e) => e.checkVisibility()).map((e) => { let deep = -1; for (let p = e; p; p = p.parentElement) if (p.role === "group") deep++; const c = e.cloneNode(false); return "  ".repeat(Math.max(0, deep)) + (e.hasAttribute("selected") || e.ariaSelected === "true" ? "> " : "- ") + use.text(e).slice(0, 140); }).join("\n");
const active = () => { let e = document.activeElement; while (e?.shadowRoot?.activeElement) e = e.shadowRoot.activeElement; return e; };
const press = async (key, o = {}) => { const at = active() ?? document.body; const e = new KeyboardEvent("keydown", {key, code: o.code ?? key, keyCode: o.keyCode ?? 0, bubbles: true, cancelable: true, composed: true, ...o}); at.dispatchEvent(e); at.dispatchEvent(new KeyboardEvent("keyup", {key, bubbles: true, composed: true, ...o})); await calm(); return e.defaultPrevented; };
const select = async (q, focus = true) => { const n = typeof q === "string" ? await node(q) : q; await use.Common.Revealer.reveal(n); tree.selectDOMNode(n, focus); await use.sleep(250); await calm(); return n; };
const work = () => use.inPage("document.querySelector('#work')?.outerHTML ?? document.body.outerHTML");
const editing = async () => { for (let i = 0; i < 20 && !use.UI.UIUtils.isEditing(); i++) await use.sleep(25); await use.sleep(50); return use.UI.UIUtils.isEditing(); };
const chosen = () => { const n = tree.selectedDOMNode(); return n ? n.simpleSelector() || n.nodeName() : "nothing"; };
const undo = async () => { await use.SDK.DOMModel.DOMModelUndoStack.instance().undo(); await calm(); };
const redo = async () => { await use.SDK.DOMModel.DOMModelUndoStack.instance().redo(); await calm(); };
const typeInto = (text) => { const e = active(); const s = e.getRootNode().getSelection?.() ?? getSelection(); e.textContent = text; e.dispatchEvent(new InputEvent("input", {bubbles: true, composed: true, inputType: "insertText"})); return e; };
const out = [], state = async (what) => out.push("--- " + what + ": " + chosen(), await work(), shown());
const host = use.Host.InspectorFrontendHost.InspectorFrontendHostInstance;
await use.UI.ViewManager.ViewManager.instance().showView("elements");
`

const elementsPage = `<!doctype html><html lang=en><head><title>Elements</title><style>#b { color: red } .hid { display: none }</style></head>
<body><div id=work class="one two"><p id=a title="The title" data-x=1>First <b>bold</b> text</p><!-- a comment --><ul id=l><li id=b>One</li><li id=c>Two</li><li id=d>Three</li></ul><img id=i alt=none><span id=s>short</span></div>
<div id=host></div><svg id=v width=20 height=20><circle id=o r=8 cx=10 cy=10 /></svg><p id=long>` + "Long text that goes on. Long text that goes on. Long text that goes on. Long text that goes on. Long text that goes on." + `</p>
<script>document.querySelector("#host").attachShadow({mode: "open"}).innerHTML = "<i id=in>inside</i><slot></slot>";
var bench = () => 0, clicks = 0; document.querySelector("#b").addEventListener("click", function clicked() { clicks++; });</script></body></html>`

// elementsSteps are done one after another in both browsers' tools; each begins with the page as new.
var elementsSteps = map[string][]networkStep{
	"edit": {
		{"attributes", `await select("#a"); await state("selected");
out.push("Enter " + await press("Enter"), "editing " + await editing() + " " + use.text(active()));
typeInto('title="Changed" class="new"'); await press("Enter"); await state("title edited");
out.push("editing " + use.UI.UIUtils.isEditing());
await undo(); await state("undone"); await redo(); await state("redone"); await undo();
await select("#b"); tree.addNewAttribute(await node("#b")); await calm();
out.push("new attribute " + await editing());
typeInto('hidden aria-label="<&>\'"'); await press("Enter"); await state("attribute added");
await undo();
await select("#c"); tree.startEditing(await node("#c"), "id"); await calm(); await editing(); out.push("editing " + use.text(active())); typeInto(''); await press("Enter"); await state("id taken away");
await undo(); await state("undone");
await select("#c"); tree.startEditing(await node("#c"), "id"); await calm(); await editing(); typeInto('id="never"'); await press("Escape"); await state("given up");`, nil},
		{"names", `await select("#s"); const r = row(await node("#s"));
const name = use.all(".webkit-html-tag-name", r)[0]; name.dispatchEvent(new MouseEvent("dblclick", {bubbles: true, cancelable: true, composed: true, detail: 2})); await calm();
out.push("editing " + await editing() + " " + use.text(active()));
typeInto("strong"); await press("Enter"); await state("renamed"); await undo(); await state("undone");
await select("#a b"); { const t = use.all(".webkit-html-text-node", row(await node("#a b")))[0]; t?.dispatchEvent(new MouseEvent("dblclick", {bubbles: true, cancelable: true, composed: true, detail: 2})); await calm(); }
out.push("editing " + await editing() + " " + use.text(active()));
typeInto("a < b & c"); await press("Enter"); await state("text edited"); await undo(); await state("undone");`, nil},
		{"html", `const edit = async (q, change) => { const n = await select(q); await press("F2"); let editor; await use.until("the editor", () => editor = use.all("devtools-text-editor", tree.element)[0]); await calm();
const text = editor.state.doc.toString(); out.push("--- F2 on " + q, text); if (change === null) { editor.editor.focus(); await press("Escape"); } else { editor.editor.dispatch({changes: {from: 0, to: text.length, insert: change}}); editor.editor.focus(); await press("Enter", {ctrlKey: true, code: "Enter", keyCode: 13}); } await use.sleep(200); await calm(); await state("after"); };
await edit("#l", '<ol id="l"><li>new</li></ol>'); await undo(); await state("undone");
await edit("#b", '<li id="b">One</li><li>One and a half</li>text'); await undo();
await edit("#a", null);
await edit("#c", ''); await undo(); await state("undone");
await edit("#o", '<rect id="o" width="5" height="5"/>'); out.push(await use.inPage("document.querySelector('#v').outerHTML + document.querySelector('#v').firstChild.namespaceURI")); await undo(); out.push(await use.inPage("document.querySelector('#v').outerHTML"));`, nil},
	},
	"move": {
		{"keys", `await select("#b"); await press("ArrowDown", {ctrlKey: true}); await state("down"); await press("ArrowDown", {ctrlKey: true}); await state("down twice"); await press("ArrowDown", {ctrlKey: true}); await state("at the end"); await press("ArrowUp", {ctrlKey: true}); await state("up");
await undo(); await undo(); await undo(); await state("undone");
await press("Delete"); await state("deleted"); await undo(); await state("undone");
await select("#b"); await press("Backspace"); await state("deleted"); await undo();
await select("#d"); tree.duplicateNode(await node("#d")); await calm(); await state("duplicated"); await undo(); await state("undone");`, nil},
		{"drag", `const drag = async (q, to, closing) => { const n = await select(q), t = typeof to === "string" ? await node(to) : to; const data = new DataTransfer(); const from = row(n), over = row(t, closing);
const fire = (e, type) => { const v = new DragEvent(type, {bubbles: true, cancelable: true, composed: true, dataTransfer: data}); e.dispatchEvent(v); return v.defaultPrevented; };
const said = [from.draggable, fire(from, "dragstart"), JSON.stringify(data.getData("text/plain")), fire(over, "dragover"), use.all(".elements-drag-over", tree.element).map(use.text).join(" | ")]; fire(over, "drop"); fire(from, "dragend"); await calm(); await state("drag " + q + " to " + to + " " + said.join(", ")); };
await drag("#d", "#b"); await undo(); await drag("#a", "#l"); await undo(); await drag("#s", "#work", true); await undo(); await drag("#work", "#l"); await drag("body", "#l"); await state("undone");`, nil},
		{"clipboard", `const real = host.copyText; host.copyText = (t) => out.push("COPIED " + t);
try {
const clip = async (type) => { const data = new DataTransfer(), e = new Event("clipboard-" + type, {bubbles: true, cancelable: true}); const o = new Event(type); Object.defineProperty(o, "clipboardData", {value: data}); e.original = o; (active() ?? tree.element).dispatchEvent(new CustomEvent("clipboard-" + type, {bubbles: true, cancelable: true, composed: true, detail: o})); await use.sleep(100); await calm(); out.push(type + " " + JSON.stringify(data.getData("text/plain"))); };
const menu = async (q, label) => { const n = await select(q); const m = new use.UI.ContextMenu.ContextMenu(new MouseEvent("contextmenu")); const items = []; await Elements.DOMTreeContextMenu; };
await select("#a"); tree.performCopyOrCut(false, await node("#a")); await use.sleep(100); await select("#l"); tree.pasteNode(await node("#l")); await calm(); await state("copied into #l"); await undo(); await state("undone");
await select("#s"); tree.performCopyOrCut(true, await node("#s")); await calm(); out.push("in clipboard " + use.all(".in-clipboard", tree.element).map(use.text).join(" | "));
out.push("can paste " + tree.canPaste(await node("#s")) + tree.canPaste(await node("#l")) + tree.canPaste(await node("html")));
tree.pasteNode(await node("#l")); await calm(); await state("cut into #l"); await undo(); await state("undone");
await select("#host"); tree.performCopyOrCut(false, await node("#host"), true); await use.sleep(100);
for (const q of ["#a", "#a b", "#l li:nth-child(2)", "circle", "body", "html"]) { const n = await node(q); await tree.copyCSSPath(n); await tree.copyJSPath(n); await tree.copyXPath(n); await tree.copyFullXPath(n); await tree.copyOuterHTML(n); }
const inside = (await (await node("#host")).shadowRoots()[0].getChildNodesPromise())[0]; await tree.copyCSSPath(inside); await tree.copyJSPath(inside); await tree.copyXPath(inside);
await tree.copyStyles(await node("#b"));
} finally { host.copyText = real; }`, nil},
	},
	"around": {
		{"hide", `await select("#b"); await press("h"); await state("hidden"); out.push(await use.inPage("getComputedStyle(document.querySelector('#b')).visibility")); out.push("marked " + tree.isToggledToHidden(await node("#b")));
await press("h"); await state("shown"); out.push(await use.inPage("getComputedStyle(document.querySelector('#b')).visibility + document.querySelector('#b').className"));`, nil},
		{"keyboard", `await select("#l"); const go = async (k, o) => { await press(k, o); out.push(k + " -> " + chosen() + (tree.selectedClosingTag() ? " (its end)" : "")); };
for (const k of ["ArrowRight", "ArrowRight", "ArrowDown", "ArrowDown", "ArrowDown", "ArrowUp", "ArrowLeft", "ArrowLeft", "ArrowLeft", "ArrowRight", "ArrowDown", "ArrowDown", "ArrowDown", "Home", "End", "PageUp"]) await go(k);
await state("after the keys");`, nil},
		{"expand", `await tree.expandRecursively(await node("body")); await calm(); await state("all open"); tree.collapseChildren(await node("body")); await calm(); await state("closed again");`, nil},
		{"menu", `const menus = async (n, what) => { await select(n); const real = use.UI.ContextMenu.ContextMenu.prototype.show; let m; use.UI.ContextMenu.ContextMenu.prototype.show = async function() {};
try { m = await tree.showContextMenu(n, new MouseEvent("contextmenu", {bubbles: true})); await use.sleep(50); } finally { use.UI.ContextMenu.ContextMenu.prototype.show = real; }
const l = []; const walk = (items, at) => { for (const i of items) if (i.subItems) walk(i.subItems, at + i.label + " > "); else if (i.type === "separator") l.push("-"); else l.push(at + i.label + (i.enabled === false ? " (off)" : "") + (i.checked ? " (on)" : "") + (i.shortcut ? " [" + i.shortcut + "]" : "")); };
if (m) walk(m.buildDescriptor().subItems ?? [], ""); out.push("--- menu of " + what, ...l); };
await menus(await node("#b"), "#b"); await menus(await node("body"), "body"); await menus((await (await node("#work")).getChildNodesPromise())[1], "the comment"); await menus((await (await node("#a")).getChildNodesPromise())[0], "a text"); await menus((await node("#host")).shadowRoots()[0], "the shadow root"); await menus(dom.existingDocument(), "the document"); await menus(await node("#i"), "#i");`, nil},
		{"search", `const view = panel.searchableView(), SC = use.UI.SearchableView.SearchConfig;
// A result that isn't in the tree yet is asked for, and marked when it comes.
const marked = async () => { for (let i = 0; i < 500 && panel.searchResults?.length && !tree.searchMatchNode?.(); i++) await use.sleep(20); await calm(); };
for (const q of ["bold", "#b", "li", "//li[2]", "LI", "text", "title=", "inside", "comment", "nowhere", "li:nth-child(3)", "Fir", "<li", "id=\"c\""]) { panel.performSearch(new SC(q, false, false), true, false); await use.sleep(250); await marked(); const l = []; for (let i = 0; i < 4; i++) { l.push(tree.searchMatchNode?.() ? (tree.searchMatchNode().simpleSelector() || tree.searchMatchNode().nodeName()) : "-"); panel.jumpToNextSearchResult(); await use.sleep(200); await marked(); } out.push(q + " -> " + use.all(".search-results-matches, .search-results-count", view.element).map(use.text).join("") + " " + l.join(" ") + " | " + use.all(".highlighted-search-result", tree.element).map(use.text).join(",")); panel.onSearchCanceled(); }`, nil},
		{"crumbs", `const crumbs = () => use.all("li.crumb", panel.element).map((e) => (e.classList.contains("selected") ? ">" : "") + use.text(e)).join(" / ");
for (const q of ["#a b", "#c", "circle", "html"]) { await select(q); out.push(q + ": " + crumbs()); }
await select((await (await node("#host")).shadowRoots()[0].getChildNodesPromise())[0]); out.push("inside: " + crumbs());`, nil},
	},
	"changes": {
		{"meanwhile", `await select("#c"); const js = async (s) => { await use.inPage(s + "; 0"); await use.sleep(80); await calm(); await state(s); };
await js("document.querySelector('#b').remove()"); await js("document.querySelector('#c').className = 'k'"); await js("document.querySelector('#c').remove()"); await js("document.querySelector('#l').append(document.querySelector('#a'))"); await js("document.querySelector('#d').firstChild.data = 'Other'"); await js("document.querySelector('#s').innerHTML = '<u>1</u><u>2</u>'"); await js("document.querySelector('#l').replaceChildren()"); await js("document.querySelector('#work').innerHTML = '<p id=z>All new</p>'"); await js("document.querySelector('#work').remove()");`, nil},
		{"many", `await use.inPage("document.body.insertAdjacentHTML('beforeend', '<ol id=many>' + Array.from({length: 620}, (_, i) => '<li id=m' + i + '>' + i + '</li>').join('') + '</ol>'); 0"); await use.sleep(100);
await select("#many"); tree.setNodeExpanded(await node("#many"), true); await calm(); const count = () => rows().filter((e) => /id="m\d/.test(use.text(e))).length; out.push("rows " + count(), use.all(".elements-tree-expand-all", tree.element).map(use.text).join());
await select("#m600"); out.push(chosen() + " rows " + count()); await use.inPage("document.querySelector('#m3').remove(); 0"); await use.sleep(100); await calm(); out.push("rows " + count() + " " + chosen()); tree.expandAllChildren(await node("#many")); await calm(); out.push("rows " + count());`, nil},
		{"breakpoints", `const D = await use.at("panels/browser_debugger/browser_debugger.js"), BM = use.main().model(use.SDK.DOMDebuggerModel.DOMDebuggerModel), dbg = use.main().model(use.SDK.DebuggerModel.DebuggerModel);
const named = (n) => n ? (n.simpleSelector() || n.nodeName()) + " in " + n.parentNode?.simpleSelector() : "unknown"; const paused = async (type, q, script) => { const n = await node(q); BM.setDOMBreakpoint(n, type); await use.sleep(80); void use.main().runtimeAgent().invoke_evaluate({expression: "setTimeout(() => { " + script + " }, 0); 0"}); let d; for (let i = 0; i < 60 && !d; i++) { await use.sleep(50); d = dbg.debuggerPausedDetails(); }
out.push(type + " on " + q + " " + script + ": " + (d ? d.reason + " " + JSON.stringify(d.auxData ? {type: d.auxData.type, insertion: d.auxData.insertion, target: d.auxData.targetNodeId ? named(dom.nodeForId(d.auxData.targetNodeId)) : ""} : null) + " " + d.callFrames[0].location().lineNumber : "not paused")); await use.sleep(600); if (d) { out.push("  " + use.all(".status, .status-main, .status-sub", document.body).map(use.text).join(" / ")); } await calm(); out.push("  " + use.all(".elements-gutter-decoration", tree.element).length + " marks, " + BM.domBreakpoints().map((b) => b.type + " " + b.enabled + " " + b.node.simpleSelector()).join(", ")); for (let i = 0; d && i < 4; i++) { dbg.resume(); await use.until("resumed", () => dbg.debuggerPausedDetails() !== d); await use.sleep(300); d = dbg.debuggerPausedDetails(); if (d) { await use.sleep(300); out.push("  again " + d.reason + " " + JSON.stringify(d.auxData ? {type: d.auxData.type, insertion: d.auxData.insertion, target: d.auxData.targetNodeId ? named(dom.nodeForId(d.auxData.targetNodeId)) : ""} : null) + " " + d.callFrames[0].location().lineNumber + ":" + d.callFrames[0].location().columnNumber + " " + use.all(".status, .status-main, .status-sub", document.body).map(use.text).join(" / ")); } } };
await paused("attribute-modified", "#b", "document.querySelector('#b').title = 'x'"); await paused("attribute-modified", "#b", "document.querySelector('#c').title = 'x'"); await paused("subtree-modified", "#l", "document.querySelector('#d').append('more')"); await paused("subtree-modified", "#l", "document.querySelector('#c').remove()"); await paused("node-removed", "#a", "document.querySelector('#a').remove()"); await use.sleep(100); out.push(BM.domBreakpoints().map((b) => b.type + " " + b.node.simpleSelector()).join(", ")); BM.removeAllDOMBreakpoints(); await use.sleep(80); await paused("subtree-modified", "#work", "document.querySelector('#s').textContent = 'n'"); BM.removeAllDOMBreakpoints();`, nil},
	},
}

// TestElementsUse uses the Elements panel as a web developer does, and compares with
// testdata/toolselements, what the tools of Chromium 162 said and did on the same page.
// DEVTOOLS_CHROMIUM names that browser, to ask it again.
func TestElementsUse(t *testing.T) {
	useTools(t, "toolselements", elementsUse, map[string]string{"/": elementsPage}, elementsSteps)
}

// useTools does the steps of each group, every one on a new page, and compares.
func useTools(t *testing.T, folder, use string, pages map[string]string, groups map[string][]networkStep) {
	for name, steps := range groups {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page, ok := pages[r.URL.Path]
				if !ok {
					networkPages(w, r)
					return
				}
				kind := map[string]string{".js": "text/javascript", ".css": "text/css", ".json": "application/json"}[path.Ext(r.URL.Path)]
				if kind == "" {
					kind = "text/html"
				}
				w.Header().Set("Content-Type", kind+"; charset=utf-8")
				_, _ = io.WriteString(w, page)
			}))
			t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
			run := func(b networkBrowser) []string {
				b.inTools("(async () => { " + networkUse + "; return 1 })()")
				var out []string
				for _, s := range steps {
					start := time.Now()
					got := b.inTools("(async () => { await use.reload(); try { " + use + "try { " + s.script + " } catch (e) { out.push('FAILED ' + e) } return use.lines(out); } catch (e) { return use.lines(['FAILED to begin ' + e]); } })()")
					t.Logf("%s: %v", s.name, time.Since(start).Round(time.Millisecond))
					var text string
					if json.Unmarshal([]byte(got), &text) == nil {
						got = text
					}
					out = append(out, strings.ReplaceAll(s.name+strings.ReplaceAll(strings.ReplaceAll(got, srv.URL, "SITE"), strings.TrimPrefix(srv.URL, "http://"), "HOST"), "\r", ""))
				}
				return out
			}
			file := "testdata/" + folder + "/" + name + ".txt"
			if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
				c := openChromiumTools(t, chromium, srv.URL+"/")
				c.open()
				text := "== " + strings.Join(run(c), "\n== ") + "\n"
				if err := os.MkdirAll("testdata/"+folder, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Split(strings.TrimSuffix(strings.TrimPrefix(strings.ReplaceAll(string(b), "\r", ""), "== "), "\n"), "\n== ")
			r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")
			g := &gomiumTools{t: t, r: r}
			g.open()
			got := run(g)
			if to := os.Getenv("GOMIUM_SHOTS"); to != "" { // to look at all of it
				_ = os.WriteFile(to+"/"+name+".txt", []byte("== "+strings.Join(got, "\n== ")+"\n"), 0o600)
			}
			for i, w := range want {
				if one := append(got, make([]string, i+1)...)[i]; one != w {
					t.Errorf("%s", fmt.Sprintf("--- got\n%s\n--- in Chromium\n%s", without(one, w), without(w, one)))
				}
			}
		})
	}
}
