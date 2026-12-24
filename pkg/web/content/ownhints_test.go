package content

import (
	"testing"

	"godeep/pkg/web/fetch"
	"godeep/pkg/web/mode"
)

// Scripts read the same as the headers say.
func TestOwnHintsInScripts(t *testing.T) {
	const js = `const d = navigator.userAgentData; d ? navigator.userAgent.includes("Gomium/") + JSON.stringify(d.brands) + d.mobile : "none"`
	for at, want := range map[string]string{
		"https://accounts.google.com/": `true[{"brand":"Gomium","version":"0"},{"brand":"Not/A)Brand","version":"8"}]false`,
		"https://www.nytimes.com/":     "none",
	} {
		m, err := mode.Builtin().Mode("native", "windows") // it names the second one too
		if err != nil {
			t.Fatal(err)
		}
		f := fetch.New()
		f.SetMode(m)
		p, err := LoadHTMLWithOptions(t.Context(), at, "<!doctype html><title>x</title>", Options{Fetcher: f})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := p.EvalV8(t.Context(), js); got != want {
			t.Errorf("%s: %v %v", at, got, err)
		}
		_ = p.Close()
	}
}
