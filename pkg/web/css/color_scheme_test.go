package css

import (
	"image/color"
	"testing"

	"godeep/pkg/web/dom"
)

func TestColorSchemeAndLightDark(t *testing.T) {
	src := `<!doctype html>
<html>
<head><style>
  html { color-scheme: light dark; background: light-dark(#eee, #222); }
  .force-dark { color-scheme: dark; background-color: light-dark(rgb(250, 250, 250), rgb(16, 16, 16)); }
  .force-light { color-scheme: light; color: CanvasText; background-color: Canvas; }
</style></head>
<body>
  <p id="p">Hello</p>
  <div id="dark" class="force-dark"><span>Dark</span></div>
  <div id="light" class="force-light"><span>Light</span></div>
</body>
</html>`

	doc, err := dom.ParseString(src)
	if err != nil {
		t.Fatal(err)
	}
	cssText := doc.First("style").TextContent()
	htmlEl := doc.First("html")
	pEl := doc.ByID("p")
	darkEl := doc.ByID("dark")
	lightEl := doc.ByID("light")

	order := 0
	rules := Parse(cssText, OriginAuthor, &order)

	// Dark preference: html uses dark scheme, white default text, #222 background.
	darkRS := NewRuleSet(rules)
	darkRS.SetDarkMode(true)
	darkStyles := darkRS.Apply(doc)

	if !darkStyles[htmlEl].UsedDarkScheme {
		t.Fatal("expected html UsedDarkScheme=true in dark mode")
	}
	if got, want := darkStyles[htmlEl].Background, (color.NRGBA{0x22, 0x22, 0x22, 0xff}); got != want {
		t.Errorf("dark html bg = %v, want %v", got, want)
	}
	if got, want := darkStyles[pEl].Color, (color.NRGBA{0xff, 0xff, 0xff, 0xff}); got != want {
		t.Errorf("dark p inherited color = %v, want %v", got, want)
	}
	if got, want := darkStyles[lightEl].Background, (color.NRGBA{0xff, 0xff, 0xff, 0xff}); got != want {
		t.Errorf("force-light Canvas bg = %v, want %v", got, want)
	}
	if got, want := darkStyles[lightEl].Color, (color.NRGBA{0, 0, 0, 0xff}); got != want {
		t.Errorf("force-light CanvasText color = %v, want %v", got, want)
	}

	// Light preference: html uses light scheme, black default text, #eee background,
	// while .force-dark still resolves dark branch.
	lightRS := NewRuleSet(rules)
	lightRS.SetDarkMode(false)
	lightStyles := lightRS.Apply(doc)

	if lightStyles[htmlEl].UsedDarkScheme {
		t.Fatal("expected html UsedDarkScheme=false in light mode")
	}
	if got, want := lightStyles[htmlEl].Background, (color.NRGBA{0xee, 0xee, 0xee, 0xff}); got != want {
		t.Errorf("light html bg = %v, want %v", got, want)
	}
	if got, want := lightStyles[pEl].Color, (color.NRGBA{0, 0, 0, 0xff}); got != want {
		t.Errorf("light p inherited color = %v, want %v", got, want)
	}
	if !lightStyles[darkEl].UsedDarkScheme {
		t.Fatal("expected .force-dark UsedDarkScheme=true even in light mode")
	}
	if got, want := lightStyles[darkEl].Background, (color.NRGBA{16, 16, 16, 255}); got != want {
		t.Errorf("force-dark bg = %v, want %v", got, want)
	}
	if got, want := lightStyles[darkEl].Color, (color.NRGBA{0xff, 0xff, 0xff, 0xff}); got != want {
		t.Errorf("force-dark default color = %v, want %v", got, want)
	}
}
