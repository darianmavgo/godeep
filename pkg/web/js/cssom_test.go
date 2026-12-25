package js

import (
	"encoding/json"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Expected values below are what Chromium (out/Default/chrome.exe, headless,
// 2026-12-21) returned for the same probes.

func TestCSSOMPropertyTable(t *testing.T) {
	if len(cssomCamel) != 758 {
		t.Fatalf("props = %d, want Chromium's 758", len(cssomCamel))
	}
	for _, c := range []string{"opacity", "boxShadow", "textShadow", "transform", "transition", "animationName",
		"pointerEvents", "backgroundImage", "borderImage", "borderRadius", "backdropFilter", "gridTemplateColumns",
		"webkitTransform", "webkitBoxShadow", "float", "content", "gap", "zIndex"} {
		found := false
		for _, n := range cssomCamel {
			if n == c {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s missing from property table", c)
		}
	}
	for name := range cssomProps {
		if !strings.HasPrefix(name, "-webkit-") && strings.HasPrefix(name, "-") {
			t.Errorf("odd property name %q", name)
		}
	}
	for _, tc := range [][2]string{{"-webkit-opacity", "opacity"}, {"-webkit-transform", "transform"}, {"OPACITY", "opacity"},
		{"-webkit-text-fill-color", "-webkit-text-fill-color"}, {"--Foo", "--Foo"}, {"-moz-transform", ""}, {"boxShadow", ""}, {"--", ""}} {
		if got := cssomCanon(tc[0]); got != tc[1] {
			t.Errorf("canon(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestCSSOMValueSerialization(t *testing.T) {
	cases := []struct{ prop, in, want string }{
		{"opacity", ".55", "0.55"},
		{"opacity", "1.0", "1"},
		{"background-color", "rgba(150,255,150,.5)", "rgba(150, 255, 150, 0.5)"},
		{"background-color", "hsla(120,40%,100%,.5)", "rgba(255, 255, 255, 0.5)"},
		{"color", "#fff", "rgb(255, 255, 255)"},
		{"color", "#11223380", "rgba(17, 34, 51, 0.5)"},
		{"color", "Red", "red"},
		{"color", "rgb(1 2 3 / 50%)", "rgba(1, 2, 3, 0.5)"},
		{"color", "currentColor", "currentcolor"},
		{"width", "10.50px", "10.5px"},
		{"z-index", "007", "7"},
		{"line-height", "1.0", "1"},
		{"margin", "0", "0px"},
		{"margin", "1px 2px 1px 2px", "1px 2px"},
		{"transform", "scale(1.50)", "scale(1.5)"},
		{"display", "FLEX", "flex"},
		{"display", "inline flex", "inline-flex"},
		{"pointer-events", "auto", "auto"},
		{"background", "url(https://),url(https://),red url(https://)", `url("https://"), url("https://"), red url("https://")`},
		{"content", "'x'", `"x"`},
		{"width", "calc(1px + 2%)", "calc(2% + 1px)"},
		{"width", "var(--w)", "var(--w)"},
		{"display", "inherit", "inherit"},
		{"--Foo", " bar ", "bar"},
		{"font-weight", "950", "950"},
		{"aspect-ratio", "16 / 9", "16 / 9"},
		{"box-shadow", "0 0 4px rgba(0,0,0,.5)", "0 0 4px rgba(0, 0, 0, 0.5)"},
		{"grid-template-columns", "repeat(3, 1fr)", "repeat(3, 1fr)"},
		{"background-image", "linear-gradient(#9f9, white)", "linear-gradient(#9f9, white)"},
	}
	for _, tc := range cases {
		got, ok := cssomValue(tc.prop, tc.in)
		if !ok || got != tc.want {
			t.Errorf("value(%s, %q) = %q, %v; want %q", tc.prop, tc.in, got, ok, tc.want)
		}
	}
	for _, bad := range [][2]string{{"display", "foo"}, {"width", "10"}, {"width", "-5px"}, {"opacity", "abc"},
		{"z-index", "1.5"}, {"font-weight", "1001"}, {"transform", "foo(1)"}, {"color", "bogus"}, {"color", "red;"},
		{"display", "flex !important"}, {"display", ""}, {"foo", "bar"}, {"color", "rgb(1,2)"}, {"color", "#12"}} {
		if got, ok := cssomValue(bad[0], bad[1]); ok {
			t.Errorf("value(%s, %q) = %q, want invalid", bad[0], bad[1], got)
		}
	}
}

func TestCSSOMParseDeclarations(t *testing.T) {
	// Modernizr's opacity probe: aliases collapse into one declaration.
	got := cssomParse(strings.Join([]string{"", "-webkit-", "-moz-", "-o-", "-ms-", ""}, "opacity:.55;"))
	if len(got) != 1 || got[0] != (cssomDecl{name: "opacity", value: "0.55"}) {
		t.Fatalf("opacity probe parse = %+v", got)
	}
	got = cssomParse("color:red;foo:bar;opacity:.5;display:bogus;color:blue !IMPORTANT;color:green")
	want := []cssomDecl{{name: "opacity", value: "0.5"}, {name: "color", value: "blue", prio: "important"}}
	if len(got) != len(want) {
		t.Fatalf("parse = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parse = %+v, want %+v", got, want)
		}
	}
	got = cssomParse(`background:url("a;b.png") no-repeat; --x: {a}`)
	if len(got) != 10 || got[9].value != "{a}" || got[0].value != `url("a;b.png")` || got[4].value != "no-repeat" {
		t.Fatalf("quoted semicolon parse = %+v", got)
	}
}

func TestCSSOMSupports(t *testing.T) {
	decls := []struct {
		p, v string
		want bool
	}{
		{"display", "flex", true}, {"display", "grid", true}, {"display", "foo", false},
		{"box-shadow", "1px 1px", true}, {"boxShadow", "1px 1px", false},
		{"transform", "scale(1)", true}, {"perspective", "1px", true}, {"transition", "all", true},
		{"animation-name", "a", true}, {"text-shadow", "1px 1px", true}, {"pointer-events", "auto", true},
		{"opacity", ".5", true}, {"opacity", "x", false}, {"color", "rgba(0,0,0,.5)", true}, {"color", "bogus", false},
		{"--x", "anything", true}, {"width", "10", false}, {"width", "10px", true}, {"width", "calc(1px + 2%)", true},
		{"foo", "bar", false}, {"-webkit-transform", "none", true}, {"-moz-transform", "none", false},
		{"position", "sticky", true}, {"gap", "1px", true}, {"background", "red url(x)", true},
		{"display", "flex !important", false}, {"display", "", false}, {"color", "red;", false},
		{"filter", "blur(2px)", true}, {"backdrop-filter", "blur(2px)", true}, {"display", "inherit", true},
		{"font-weight", "bold", true}, {"font-weight", "950", true}, {"font-weight", "1001", false},
		{"z-index", "1.5", false}, {"z-index", "auto", true}, {"transform", "foo(1)", false},
		{"transform-style", "preserve-3d", true}, {"border-radius", "5px / 3px", true},
		{"background-image", "linear-gradient(red, blue)", true}, {"display", "inline flex", true},
		{"align-items", "center", true}, {"aspect-ratio", "16 / 9", true},
	}
	for _, tc := range decls {
		if got := cssomSupportsDecl(tc.p, tc.v); got != tc.want {
			t.Errorf("CSS.supports(%q, %q) = %v, want %v", tc.p, tc.v, got, tc.want)
		}
	}
	conds := []struct {
		c    string
		want bool
	}{
		{"display: grid", true}, {"(display: grid)", true}, {"(display:grid) and (gap: 1px)", true},
		{"not (display: foo)", true}, {"(display: foo) or (display: flex)", true},
		{"selector(:has(a))", true}, {"selector(a > b)", true}, {"selector(:foo)", false},
		{"(foo: bar)", false}, {"display:flex", true}, {"((display:flex))", true},
		{"font-tech(color-COLRv1)", true}, {"(display: grid) and (not (display: inline-grid))", false},
		{"garbage", false}, {"(transform-style: preserve-3d)", true}, {"(--x: 1)", true},
		{"selector(::before)", true}, {"(width:calc(1px))", true}, {"(display: grid) and (display: flex) or (color: red)", false},
	}
	for _, tc := range conds {
		if got := cssomSupports(tc.c); got != tc.want {
			t.Errorf("CSS.supports(%q) = %v, want %v", tc.c, got, tc.want)
		}
	}
}

func newStyleRuntime(t *testing.T) *Runtime {
	t.Helper()
	rt, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	doc, err := dom.ParseString(`<!doctype html><html><head></head><body><div id="d" style="color: red; margin: 1px 2px"></div></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	BindDOM(rt, doc, nil)
	if err := rt.RunPrelude(); err != nil {
		t.Fatal(err)
	}
	return rt
}

// evalJSON runs an expression and decodes its JSON.stringify result.
func evalJSON(t *testing.T, rt *Runtime, expr string, out any) {
	t.Helper()
	v, err := rt.EvalAny("JSON.stringify((() => { " + expr + " })())")
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	s, _ := v.(string)
	if err := json.Unmarshal([]byte(s), out); err != nil {
		t.Fatalf("%s: %q: %v", expr, s, err)
	}
}

func TestElementStyleModernizrProbes(t *testing.T) {
	rt := newStyleRuntime(t)
	var got map[string]any
	// These are Modernizr 3's tests (opacity, rgba, hsla, multiplebgs,
	// cssgradients, csspointerevents, textshadow, and testAllProps with a
	// value, which goes through CSS.supports).
	evalJSON(t, rt, `
		const st = () => document.createElement('a').style;
		const prefixes = ['', '-webkit-', '-moz-', '-o-', '-ms-', ''];
		const r = {};
		let s = st(); s.cssText = prefixes.join('opacity:.55;'); r.opacity = /^0.55$/.test(s.opacity); r.opacityText = s.cssText;
		s = st(); s.cssText = 'background-color:rgba(150,255,150,.5)'; r.rgba = ('' + s.backgroundColor).indexOf('rgba') > -1; r.rgbaVal = s.backgroundColor;
		s = st(); s.cssText = 'background-color:hsla(120,40%,100%,.5)'; r.hsla = s.backgroundColor.indexOf('rgba') > -1 || s.backgroundColor.indexOf('hsla') > -1;
		s = st(); s.cssText = 'background:url(https://),url(https://),red url(https://)'; r.multiplebgs = /(url\s*\(.*?){3}/.test(s.background);
		let css = '';
		for (let i = 0; i < prefixes.length - 1; i++) css += 'background-image:' + prefixes[i] + 'linear-gradient(' + (i === 0 ? 'to ' : '') + 'left top, #9f9, white);';
		css += 'background-image:-webkit-gradient(linear,left top,right bottom,from(#9f9),to(white));';
		s = st(); s.cssText = css; r.cssgradients = ('' + s.backgroundImage).indexOf('gradient') > -1;
		s = st(); s.cssText = 'pointer-events:auto'; r.csspointerevents = s.pointerEvents === 'auto';
		r.textshadow = document.createElement('div').style.textShadow === '';
		const sup = (p, v) => CSS.supports(p, v);
		r.boxshadow = sup('box-shadow', '1px 1px'); r.csstransforms = sup('transform', 'scale(1)');
		r.csstransforms3d = sup('perspective', '1px'); r.csstransitions = sup('transition', 'all');
		r.cssanimations = sup('animation-name', 'a'); r.flexbox = sup('flex-basis', '1px');
		r.borderradius = sup('border-radius', '0px'); r.backgroundsize = sup('background-size', 'cover');
		r.inProps = ['opacity', 'boxShadow', 'textShadow', 'transform', 'transition', 'animation', 'pointerEvents',
			'backgroundColor', 'backgroundImage', 'borderImage', 'borderRadius', 'backdropFilter', 'webkitTransform',
			'WebkitTransform', 'background-color', 'cssText', 'cssFloat', 'gridTemplateColumns', 'content', 'filter']
			.every((p) => p in st());
		r.notIn = ['MozTransform', 'msTransform', 'foo', 'oTransition'].filter((p) => p in st());
		r.unknownUndefined = st().MozTransform === undefined && st().foo === undefined;
		return r;
	`, &got)
	want := map[string]any{
		"opacity": true, "opacityText": "opacity: 0.55;", "rgba": true, "rgbaVal": "rgba(150, 255, 150, 0.5)",
		"hsla": true, "multiplebgs": true, "cssgradients": true, "csspointerevents": true, "textshadow": true,
		"boxshadow": true, "csstransforms": true, "csstransforms3d": true, "csstransitions": true,
		"cssanimations": true, "flexbox": true, "borderradius": true, "backgroundsize": true,
		"inProps": true, "notIn": []any{}, "unknownUndefined": true,
	}
	for k, w := range want {
		if g, _ := json.Marshal(got[k]); string(g) != mustJSON(w) {
			t.Errorf("%s = %s, want %s", k, g, mustJSON(w))
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestElementStyleRoundTrip(t *testing.T) {
	rt := newStyleRuntime(t)
	var got map[string]any
	evalJSON(t, rt, `
		const el = document.getElementById('d');
		const s = el.style;
		const r = {};
		r.initial = [s.color, s.marginTop, s.marginLeft, s.margin, s.length];
		s.opacity = '0.5'; r.opacity = s.opacity;
		s.backgroundImage = 'linear-gradient(red, blue)'; r.bgimg = s.backgroundImage;
		s.color = 'rgba(0,0,0,0.5)'; r.color = s.color;
		s.display = 'flex'; s.display = 'foo'; r.display = s.display;
		s.width = '10'; r.width = s.width;
		s['z-index'] = '3'; r.zIndex = s.zIndex;
		s.webkitTransform = 'rotate(45deg)'; r.transform = [s.transform, s.webkitTransform, s.WebkitTransform];
		s.setProperty('box-shadow', '0 0 2px red', 'important');
		r.shadow = [s.getPropertyValue('box-shadow'), s.getPropertyPriority('box-shadow'), s.boxShadow];
		s.setProperty('--Brand', ' #f00 '); r.custom = s.getPropertyValue('--Brand');
		s.setProperty('--gone', 'red'); s.setProperty('--gone', ''); s.setProperty('--none', ''); // as React clears one
		r.removed = s.removeProperty('opacity'); r.afterRemove = s.opacity;
		s.color = ''; r.colorCleared = s.color;
		r.attr = el.getAttribute('style');
		r.items = Array.from({length: s.length}, (_, i) => s.item(i));
		r.index0 = s[0];
		s.cssText = 'color:red;foo:bar;opacity:.5'; r.cssText = [s.cssText, el.getAttribute('style')];
		s.cssFloat = 'left'; r.float = [s.cssFloat, s.float];
		s.expando = 1; r.expando = s.expando;
		let n = 0; for (const k in s) if (k === 'backgroundColor') n++; r.forIn = n;
		return r;
	`, &got)
	want := map[string]any{
		"initial":      []any{"red", "1px", "2px", "1px 2px", 5.0},
		"opacity":      "0.5",
		"bgimg":        "linear-gradient(red, blue)",
		"color":        "rgba(0, 0, 0, 0.5)",
		"display":      "flex",
		"width":        "",
		"zIndex":       "3",
		"transform":    []any{"rotate(45deg)", "rotate(45deg)", "rotate(45deg)"},
		"shadow":       []any{"0 0 2px red", "important", "0 0 2px red"},
		"custom":       "#f00",
		"removed":      "0.5",
		"afterRemove":  "",
		"colorCleared": "",
		"attr":         "margin: 1px 2px; background-image: linear-gradient(red, blue); display: flex; z-index: 3; transform: rotate(45deg); box-shadow: 0 0 2px red !important; --Brand: #f00;",
		"items":        []any{"margin-top", "margin-right", "margin-bottom", "margin-left", "background-image", "display", "z-index", "transform", "box-shadow", "--Brand"},
		"index0":       "margin-top",
		"cssText":      []any{"color: red; opacity: 0.5;", "color: red; opacity: 0.5;"},
		"float":        []any{"left", "left"},
		"expando":      1.0,
		"forIn":        1.0,
	}
	for k, w := range want {
		if g, _ := json.Marshal(got[k]); string(g) != mustJSON(w) {
			t.Errorf("%s = %s, want %s", k, g, mustJSON(w))
		}
	}
}

func TestCSSSupportsJS(t *testing.T) {
	rt := newStyleRuntime(t)
	var got []bool
	evalJSON(t, rt, `return [
		CSS.supports('display', 'flex'), CSS.supports('display: grid'), CSS.supports('(display: grid) and (gap: 1rem)'),
		CSS.supports('display', 'foo'), CSS.supports('boxShadow', '1px 1px'), CSS.supports('selector(:has(a))'),
		CSS.supports('not (display: foo)'), CSS.supports('garbage'),
	];`, &got)
	want := []bool{true, true, true, false, false, true, true, false}
	if mustJSON(got) != mustJSON(want) {
		t.Fatalf("CSS.supports = %v, want %v", got, want)
	}
}

func TestSupportsRules(t *testing.T) {
	doc, err := dom.ParseString(`<p id=p>a`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := css.Parse(`
		p { opacity: .1 }
		@supports ((-webkit-mask-image:none) or (mask-image:none)) { p { opacity: .5 } }
		@supports not (((-webkit-mask-image:none) or (mask-image:none))) { p { opacity: .9 } }
		@supports (display:grid) and (not (display:foo)) { @media screen { p { color: #123456 } } }
		@supports (-ms-ime-align:auto) { p { color: red } }`, css.OriginAuthor, &order)
	st := css.Apply(doc, rules)[doc.First("p")]
	if st.Opacity != .5 || st.Color.R != 0x12 {
		t.Errorf("opacity %v, color %v", st.Opacity, st.Color)
	}
}

// Scripts in a document without a doctype may leave out px and #.
func TestStylesInQuirksMode(t *testing.T) {
	for _, c := range [][3]string{{"width", "100", "100px"}, {"color", "ff0000", "rgb(255, 0, 0)"}, {"margin", "1 2", "1px 2px"}, {"line-height", "3", "3"}} {
		if v, _ := cssomCall([]any{"value", c[0], c[1], true}); v != c[2] {
			t.Errorf("%s: %s = %v in quirks mode, want %s", c[0], c[1], v, c[2])
		}
	}
	for _, c := range [][2]string{{"width", "100"}, {"color", "ff0000"}} {
		if v, _ := cssomCall([]any{"value", c[0], c[1], false}); v != nil {
			t.Errorf("%s: %s = %v, want nothing", c[0], c[1], v)
		}
	}
	if d, _ := cssomCall([]any{"parse", "height: 20; color: 00ff00", true}); len(d.([]any)) != 2 {
		t.Errorf("cssText in quirks mode is %v", d)
	}
}
