package content

import (
	"context"
	"image/color"
	"testing"
)

func TestColorSchemeOptionAndLiveToggle(t *testing.T) {
	html := `<!doctype html>
<html>
<head>
<style>
  body { background-color: #ffffff; color: #111111; }
  @media (prefers-color-scheme: dark) {
    body { background-color: #0d1117; color: #f0f6fc; }
  }
</style>
<style media="(prefers-color-scheme: dark)">
  #badge { background-color: #1f6feb; }
</style>
</head>
<body>
  <div id="badge">hello</div>
  <script>
    window.__initialDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    window.__initialLight = window.matchMedia('(prefers-color-scheme: light)').matches;
    window.__changes = [];
    const mql = window.matchMedia('(prefers-color-scheme: dark)');
    mql.addEventListener('change', (e) => {
      window.__changes.push(Boolean(e.matches));
    });
  </script>
</body>
</html>`

	ctx := context.Background()

	// Default (light mode).
	pLight, err := LoadHTMLWithOptions(ctx, "https://example.test/", html, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatalf("load light: %v", err)
	}
	defer pLight.Close()

	bodyLight := pLight.Doc.First("body")
	if got := pLight.Styles[bodyLight].Background; got != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("light body bg = %+v, want white", got)
	}
	if v, err := pLight.Runtime.EvalValue(`String(window.__initialDark) + "," + String(window.__initialLight)`, "check"); err != nil || v != `"false,true"` {
		t.Fatalf("light matchMedia = %q (err=%v), want \"false,true\"", v, err)
	}

	// Toggle to dark mode dynamically.
	pLight.SetColorScheme(true)
	if !pLight.DarkMode() {
		t.Fatal("expected DarkMode() == true after SetColorScheme(true)")
	}
	if got := pLight.Styles[bodyLight].Background; got != (color.NRGBA{R: 0x0d, G: 0x11, B: 0x17, A: 255}) {
		t.Fatalf("toggled dark body bg = %+v, want #0d1117", got)
	}
	badge := pLight.Doc.ByID("badge")
	if got := pLight.Styles[badge].Background; got != (color.NRGBA{R: 0x1f, G: 0x6f, B: 0xeb, A: 255}) {
		t.Fatalf("toggled dark <style media=...> badge bg = %+v, want #1f6feb", got)
	}
	if v, err := pLight.Runtime.EvalValue(`window.__changes.join(",") + "|" + window.matchMedia('(prefers-color-scheme: dark)').matches`, "check2"); err != nil || v != `"true|true"` {
		t.Fatalf("after toggle matchMedia = %q (err=%v), want \"true|true\"", v, err)
	}

	// Initial load directly in dark mode.
	pDark, err := LoadHTMLWithOptions(ctx, "https://example.test/", html, Options{
		ViewportWidth:  800,
		ViewportHeight: 600,
		DarkMode:       true,
	})
	if err != nil {
		t.Fatalf("load dark: %v", err)
	}
	defer pDark.Close()

	bodyDark := pDark.Doc.First("body")
	if got := pDark.Styles[bodyDark].Background; got != (color.NRGBA{R: 0x0d, G: 0x11, B: 0x17, A: 255}) {
		t.Fatalf("initial dark body bg = %+v, want #0d1117", got)
	}
	if v, err := pDark.Runtime.EvalValue(`String(window.__initialDark) + "," + String(window.__initialLight)`, "checkDark"); err != nil || v != `"true,false"` {
		t.Fatalf("initial dark matchMedia = %q (err=%v), want \"true,false\"", v, err)
	}
}
