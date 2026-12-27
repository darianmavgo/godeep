package gomiumgio

import (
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
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"godeep/fs/hostdir"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/devtools"
)

// networkUse is what a web developer does in the Network panel: functions of the panels'
// own, run in the tools.
const networkUse = `globalThis.use = await (async () => {
const at = (p) => import("devtools://devtools/bundled/" + p);
const [Common, SDK, UI, Workspace, Persistence, Network, Logs, HAR, Host, Platform] = await Promise.all(["core/common/common.js", "core/sdk/sdk.js", "ui/legacy/legacy.js", "models/workspace/workspace.js", "models/persistence/persistence.js", "panels/network/network.js", "models/logs/logs.js", "models/har/har.js", "core/host/host.js", "core/platform/platform.js"].map(at));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const until = async (what, fn) => { for (let i = 0; i < 400; i++) { const v = await fn(); if (v) return v; await sleep(50); } throw new Error("too long: " + what); };
const all = (q, from = document, out = []) => { for (const e of from.querySelectorAll("*")) { if (e.matches(q)) out.push(e); if (e.shadowRoot) all(q, e.shadowRoot, out); } return out; };
const text = (e) => { let s = ""; const walk = (n) => { if (n.nodeType === 3) s += n.data; else if (n.nodeName !== "STYLE") for (const c of (n.shadowRoot ?? n).childNodes) walk(c); }; walk(e); return s.replace(/\s+/g, " ").trim(); };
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
const folders = () => Persistence.IsolatedFileSystemManager.IsolatedFileSystemManager.instance().fileSystems().filter((f) => f.type() === "overrides");
const panel = async () => { await UI.ViewManager.ViewManager.instance().showView("network"); return Network.NetworkPanel.NetworkPanel.instance(); };
return { Common, SDK, UI, Workspace, Persistence, Network, Logs, HAR, Host, Platform, at, sleep, until, all, text, requests, main, calm, reload, inPage, panel, overriding, folders };
})()`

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

// networkSteps are done one after another in Gomium's tools and in Chromium's. Each gives
// what is compared, as text.
var networkSteps = map[string][]networkStep{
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
return use.requests().map((r) => [r.name(), r.hasOverriddenHeaders(), r.responseHeaders.map((h) => h.name.toLowerCase() + "=" + h.value).filter((h) => h.startsWith("x-")).sort()]);`, nil},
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

type networkBrowser interface{ inTools(js string) string }

// TestNetworkUse uses the Network panel as a web developer does, and compares with
// testdata/toolsnetwork, what the tools of Chromium 162 said and did on the same page.
// DEVTOOLS_CHROMIUM names that browser, to ask it again.
func TestNetworkUse(t *testing.T) {
	for name, steps := range networkSteps {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(networkPages))
			defer srv.Close()
			host := strings.TrimPrefix(srv.URL, "http://")
			_, port, _ := strings.Cut(host, ":")
			plain := func(s string) string {
				return regexp.MustCompile(`127\.0\.0\.1(:|%3a|%3A)`+port).ReplaceAllString(s, "HOST")
			}
			run := func(b networkBrowser, dir string) string {
				var out strings.Builder
				b.inTools("(async () => { " + networkUse + "; return 1 })()")
				for _, s := range steps {
					if s.before != nil {
						s.before(dir)
					}
					got := b.inTools("(async () => { try { " + s.script + " } catch (e) { return 'FAILED ' + e + e.stack } })()")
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
			got := strings.Split(run(g, dir), "== ")
			for i, w := range strings.Split(strings.ReplaceAll(string(want), "\r", ""), "== ") {
				if one := append(got, make([]string, i+1)...)[i]; one != w {
					t.Errorf("--- got\n%s--- in Chromium\n%s", one, w)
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
