package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestCSSEdges: what Chromium's own tests of its tools ask about the less common texts.
func TestCSSEdges(t *testing.T) {
	c := newTalker(t, newTab(t, site(t, map[string]string{"/": `<!doctype html><style>
#a/**x*/ /*y*/b, #c { color: red; --c/: 1; --d: 2 }
@media (width >= 1px) { #c { top: 0 } }
@property --n { syntax: "<length>"; inherits: false; initial-value: 1px }
#c { left: 0 }
</style><div id=c style="color: green /* foo: bar;">text</div>
<div style="position: relative; height: 50px"><div style="background: #f00; position: absolute; inset: 0"></div><p id=p style="position: absolute">over</p></div>
<input id=i><script>1</script>`})+"/"))
	c.must("DOM.enable", "{}")
	c.must("CSS.enable", "{}")
	c.ask("DOM.getDocument", "{}")
	id := func(of string) int {
		var r struct{ NodeID int }
		_ = json.Unmarshal([]byte(c.ask("DOM.querySelector", fmt.Sprintf(`{"nodeId":1,"selector":%q}`, of))), &r)
		return r.NodeID
	}
	matched := func(of string) string {
		return c.ask("CSS.getMatchedStylesForNode", fmt.Sprintf(`{"nodeId":%d}`, id(of)))
	}
	has := func(what, in string, want bool) {
		t.Helper()
		if strings.Contains(in, what) != want {
			t.Errorf("%s: %v, want %v, in %.1500s", what, !want, want, in)
		}
	}
	sheet := ""
	for _, e := range c.said() {
		if _, rest, ok := strings.Cut(e, `"styleSheetId":"`); ok && sheet == "" {
			sheet, _, _ = strings.Cut(rest, `"`)
		}
	}

	l := matched("#c")
	has(`"text":"#a b"`, l, true)
	has(`"name":"--c`, l, false)
	has(`"name":"--d"`, l, true)
	has(`"value":"green /* foo: bar"`, l, true)

	add := func(line, col int, text string) string {
		return c.ask("CSS.addRule", fmt.Sprintf(`{"styleSheetId":%q,"ruleText":%q,"location":{"startLine":%d,"startColumn":%d,"endLine":%d,"endColumn":%d}}`, sheet, text, line, col, line, col))
	}
	for _, x := range []struct {
		line, col  int
		text, want string
	}{
		{1, 3, "b {}", "Cannot insert rule inside rule selector."},
		{2, 22, "b {}", "Cannot insert rule inside rule selector."},
		{4, 6, "b {}", "Cannot insert rule in non-media rule."},
		{4, 0, "b { c { }", "Rule text is not valid."},
		{2, 23, "b {}", `"rule":`},
	} {
		has(x.want, add(x.line, x.col, x.text), true)
	}

	c.eval(`document.styleSheets[0].deleteRule(document.styleSheets[0].cssRules.length - 1)`)
	l = matched("#c")
	has(`"name":"left"`, l, false)
	has(`"name":"--d"`, l, true)

	has(`["rgb(255, 0, 0)"]`, c.ask("CSS.getBackgroundColors", fmt.Sprintf(`{"nodeId":%d}`, id("#p"))), true)

	c.must("CSS.forcePseudoState", fmt.Sprintf(`{"nodeId":%d,"forcedPseudoClasses":["disabled"]}`, id("#i")))
	c.eval(`document.styleSheets[0].insertRule("input:enabled { left: 7px }"); document.styleSheets[0].insertRule("input:disabled { right: 7px }")`)
	l = matched("#i")
	has(`"text":"input:enabled"`, l, false)
	has(`"text":"input:disabled"`, l, true)

	c.eval(`document.open(); document.write("\n\n<style>b { left: 0 }</style>"); document.close()`)
	c.ask("CSS.getMediaQueries", "{}")
	last := ""
	for _, e := range c.said() {
		if strings.Contains(e, `"CSS.styleSheetAdded"`) {
			last = e
		}
	}
	has(`"isInline":false`, last, true)
	has(`"startLine":0`, last, true)
}

// TestCSSQuirks: in quirks mode some values need no unit, and are told as they are meant.
// What a client asks for with CSS.enable is answered before it hears of the sheets.
func TestCSSQuirks(t *testing.T) {
	const page = `<style>p { height: 5; color: 00ff00 !important; zoom: 1q }</style><p style="top: 7">x`
	at := site(t, map[string]string{"/": page, "/strict": "<!doctype html>" + page})
	for path, want := range map[string]bool{"/": true, "/strict": false} {
		c := newTalker(t, newTab(t, at+path))
		if got := c.ask("CSS.enable", "{}"); !strings.Contains(got, "DOM agent needs to be enabled first.") {
			t.Error(got)
		}
		c.must("DOM.enable", "{}")
		c.s.Receive([]byte(`{"id":7001,"method":"CSS.enable"}`))
		c.s.Receive([]byte(`{"id":7002,"method":"Page.enable"}`))
		if s := strings.Join(c.said(), "\n"); strings.Contains(s, "styleSheetAdded") {
			t.Errorf("told at once: %s", s)
		}
		c.b.tick()
		if s := strings.Join(c.said(), "\n"); !strings.Contains(s, "styleSheetAdded") {
			t.Errorf("not told: %s", s)
		}
		c.ask("DOM.getDocument", "{}")
		var r struct{ NodeID int }
		_ = json.Unmarshal([]byte(c.ask("DOM.querySelector", `{"nodeId":1,"selector":"p"}`)), &r)
		l := c.ask("CSS.getMatchedStylesForNode", fmt.Sprintf(`{"nodeId":%d}`, r.NodeID))
		for _, v := range []string{`"height","value":"5px"`, `"color","value":"rgb(0, 255, 0) !important"`, `"top","value":"7px"`} {
			if strings.Contains(l, v) != want {
				t.Errorf("%s: %s: %v, in %.2500s", path, v, !want, l)
			}
		}
	}
}

// TestNoScriptsMedia: without JavaScript, by the tools, a page's (scripting: none) counts at once.
func TestNoScriptsMedia(t *testing.T) {
	c := newTalker(t, newTab(t, site(t, map[string]string{"/": `<style>@media (scripting: none) { p { color: rgb(0, 128, 0) } }</style><p>x`})+"/"))
	c.must("DOM.enable", "{}")
	c.must("CSS.enable", "{}")
	c.ask("DOM.getDocument", "{}")
	var r struct{ NodeID int }
	_ = json.Unmarshal([]byte(c.ask("DOM.querySelector", `{"nodeId":1,"selector":"p"}`)), &r)
	for _, off := range []bool{true, false} {
		c.must("Emulation.setScriptExecutionDisabled", fmt.Sprintf(`{"value":%v}`, off))
		got := c.ask("CSS.getComputedStyleForNode", fmt.Sprintf(`{"nodeId":%d}`, r.NodeID))
		if strings.Contains(got, `{"name":"color","value":"rgb(0, 128, 0)"}`) != off {
			t.Errorf("without scripts %v: %.300s", off, got)
		}
	}
}
