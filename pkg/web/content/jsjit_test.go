package content

import (
	"testing"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/v8"
)

// The switch in godeep.db reaches the engine of the pages opened after it.
func TestPageNativeLoopsSetting(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	tab := settings.ForPackage[v8.Settings](st, v8.SettingsPackage)
	const src = `<p id=o></p><script>function f(n) { let s = 0; for (let i = 0; i < n; i++) s = (s + i * 3) | 0; return s }
for (let i = 0; i < 400; i++) f(50); o.textContent = f(300000)</script>`
	for _, on := range []bool{false, true} {
		if err := tab.Put(t.Context(), v8.SettingsKey, v8.Settings{NativeLoops: on}); err != nil {
			t.Fatal(err)
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", src, Options{Store: st})
		if err != nil {
			t.Fatal(err)
		}
		if n := p.Runtime.NativeLoops(); (n > 0) != on {
			t.Errorf("setting %v: %d loops with machine code", on, n)
		}
		p.Close()
	}
}
