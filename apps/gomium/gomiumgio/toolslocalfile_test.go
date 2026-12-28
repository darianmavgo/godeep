package gomiumgio

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// TestToolsLocalFile does what Chromium's own test of the tools does with a file of the computer
// (devtools-frontend, test/e2e/sources/can-handle-special-characters): Page.navigate gets the
// scheme and the path as the system writes it, and a breakpoint stops scripts whose names have a
// space, or an escaped one.
func TestToolsLocalFile(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"special-characters.html": `<!doctype html><script src="./with%20space.js"></script><script src="./with%2520space.js"></script>`,
		"with space.js":           "function f1() {\n  return 1;\n}\n",
		"with%20space.js":         "function f2() {\n  return 2;\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g := &gomiumTools{t: t, r: openWith(t, settings.Open(memfs.New("GODEEPDATA")), "about:blank")}
	g.open()
	at, _ := json.Marshal("file://" + filepath.Join(dir, "special-characters.html"))
	if got := g.inTools(`(async () => { ` + networkUse + `; const r = await use.main().pageAgent().invoke_navigate({url: ` + string(at) + `}); return r.getError() || r.errorText || await use.until("the page", () => use.inPage("typeof f2 === 'function' && location.href")); })()`); !strings.HasPrefix(got, `"file:///`) || !strings.HasSuffix(got, `/special-characters.html"`) {
		t.Fatalf("the page is at %s", got)
	}
	got := g.inTools(`(async () => { ` + sourcesUse + `
for (const [name, call] of [["with%20space.js", "f1()"], ["with%2520space.js", "f2()"]]) {
	await open(name); await plugin().toggleBreakpoint(lineOf(1), false); await use.sleep(200);
	start(call); out.push(tabs() + ": " + await paused() + "; " + list()); await resume(); await clear(); await closeAll();
}
return out.join("\n"); })()`)
	if want := `">with space.js: other at f1:1:2 < (anonymous):0:19; with space.js:1:2 \"\"\n>with%20space.js: other at f2:1:2 < (anonymous):0:19; with%20space.js:1:2 \"\""`; got != want {
		t.Errorf("the panel said\n%s, not\n%s", got, want)
	}
}
