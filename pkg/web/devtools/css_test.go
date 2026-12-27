package devtools

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// stylesLike is like for the domain CSS. The rules of the browser's own sheet are left
// out, as Gomium has another one, and so is the order in which sheets are told of.
func stylesLike(t *testing.T, name string, pages map[string]string, steps ...string) {
	t.Helper()
	linesLike(t, name, false, pages, steps...)
}

// linesLike is stylesLike with numbers that may differ by a little if coarse is set.
func linesLike(t *testing.T, name string, coarse bool, pages map[string]string, steps ...string) {
	t.Helper()
	at := site(t, pages)
	say := func(c asker) string {
		l := &sheetNames{site: at, ids: map[string]string{}, coarse: coarse}
		c.do("DOM.enable", "")
		c.do("DOM.getDocument", `{"depth":-1}`)
		var b strings.Builder
		for _, step := range steps {
			fmt.Fprintf(&b, "=== %s\n", step)
			what, rest, _ := strings.Cut(step, " ")
			var got []string
			if what == "run" {
				got = c.run(rest)
			} else {
				for id, short := range l.ids {
					rest = strings.ReplaceAll(rest, `"`+short+`"`, `"`+id+`"`)
				}
				got = c.do(what, l.nodes(t, c, rest))
			}
			for _, m := range l.plain(t, got) {
				b.WriteString(m + "\n")
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", name+".txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	split := func(s string) (l [][]string) { // by steps
		for _, part := range strings.Split("\n"+strings.ReplaceAll(s, "\r\n", "\n"), "\n=== ")[1:] {
			l = append(l, strings.Split(part, "\n"))
		}
		return l
	}
	alike := func(a, b string) bool { return a == b }
	if coarse {
		alike = near
	}
	o := newOwn(t, at+"/")
	o.b.page.ShowMotion()
	o.b.tick()
	got, want := split(say(o)), split(string(b))
	if len(got) != len(want) {
		t.Fatalf("%s has %d steps, want %d", file, len(want), len(got))
	}
	for i := range got {
		for _, d := range unlike(got[i], want[i], alike) {
			t.Errorf("%s:\n%s", want[i][0], d)
		}
	}
}

// differ lists where two texts differ, each time up to the next lines they share.
func unlike(got, want []string, alike func(a, b string) bool) (l []string) {
	i, j := 0, 0
	for i < len(got) || j < len(want) {
		if i < len(got) && j < len(want) && alike(got[i], want[j]) {
			i, j = i+1, j+1
			continue
		}
		a, b := len(got), len(want)
		for sum := 1; sum < len(got)-i+len(want)-j; sum++ {
			for x := max(0, sum-(len(want)-j)+1); x <= sum && i+x < len(got); x++ {
				if y := sum - x; j+y < len(want) && alike(got[i+x], want[j+y]) {
					a, b, sum = i+x, j+y, len(got)+len(want)
					break
				}
			}
		}
		l = append(l, "got\n"+strings.Join(got[i:a], "\n")+"\nwant\n"+strings.Join(want[j:b], "\n"))
		i, j = a, b
	}
	return l
}

// position is where in the bytes of a command Chromium misses something.
var position = regexp.MustCompile(` at position \d+$`)

type sheetNames struct {
	coarse bool // numbers are rounded to 1/100
	site   string
	ids    map[string]string // to S0:0, where the sheet starts in the document, or its file
}

// nodes puts the ids of nodes in place of "$SELECTOR", which has to be a tag, .class or #id.
// "$>>>SCRIPT" is the node that a script gives, as one in a shadow tree.
func (l *sheetNames) nodes(t *testing.T, c asker, params string) string {
	for {
		before, rest, ok := strings.Cut(params, `"$`)
		if !ok {
			return params
		}
		sel, after, _ := strings.Cut(rest, `"`)
		var r struct{ Result struct{ NodeID int } }
		if deep, ok := strings.CutPrefix(sel, ">>>"); ok {
			params = before + given(t, c, deep) + after
			continue
		}
		got := c.do("DOM.querySelector", fmt.Sprintf(`{"nodeId":1,"selector":%q}`, sel))
		if err := json.Unmarshal([]byte(got[len(got)-1]), &r); err != nil || r.Result.NodeID == 0 {
			t.Fatalf("no %s: %s", sel, got)
		}
		params = before + fmt.Sprint(r.Result.NodeID) + after
	}
}

func given(t *testing.T, c asker, script string) string {
	var r struct {
		Result struct {
			Result struct{ ObjectID string }
			NodeID int
		}
	}
	ask := func(what string, params any) {
		b, _ := json.Marshal(params)
		got := c.do(what, string(b))
		if err := json.Unmarshal([]byte(got[len(got)-1]), &r); err != nil {
			t.Fatal(script, err, got)
		}
	}
	ask("Runtime.evaluate", map[string]any{"expression": script})
	ask("DOM.requestNode", map[string]any{"objectId": r.Result.Result.ObjectID})
	if r.Result.NodeID == 0 {
		t.Fatal("no node: ", script)
	}
	return fmt.Sprint(r.Result.NodeID)
}

func (l *sheetNames) plain(t *testing.T, messages []string) (out []string) {
	var sheets []string
	for _, m := range messages {
		var v map[string]any
		if err := json.Unmarshal([]byte(m), &v); err != nil {
			t.Fatal(err)
		}
		if m, _ := v["method"].(string); m == "CSS.fontsUpdated" || strings.HasPrefix(m, "DOM.") {
			continue
		}
		if h, ok := dig(v, "params", "header").(map[string]any); ok {
			name := fmt.Sprintf("S%v:%v", h["startLine"], h["startColumn"])
			if h["isInline"] != true {
				name = "S" + filepath.Base(fmt.Sprint(h["sourceURL"]))
			}
			for used := true; used; {
				if used = slices.Contains(sortedValues(l.ids), name); used {
					name += "+"
				}
			}
			l.ids[fmt.Sprint(h["styleSheetId"])] = name
		}
		id := l.ids[fmt.Sprint(dig(v, "params", "header", "styleSheetId"))]
		text := strings.Join(lines(l.clean(v), ""), "\n")
		if v["method"] != nil {
			sheets = append(sheets, id+"\x00"+text)
			continue
		}
		slices.Sort(sheets)
		out = append(append(out, bare(sheets)...), text)
		sheets = nil
	}
	slices.Sort(sheets)
	return append(out, bare(sheets)...)
}

func bare(l []string) (out []string) {
	for _, s := range slices.Compact(l) {
		_, s, _ = strings.Cut(s, "\x00")
		out = append(out, s)
	}
	return out
}

func sortedValues(m map[string]string) (l []string) {
	for _, v := range m {
		l = append(l, v)
	}
	return l
}

func dig(v any, path ...string) any {
	for _, k := range path {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func (l *sheetNames) clean(v any) any {
	switch v := v.(type) {
	case []any:
		v = slices.DeleteFunc(v, func(c any) bool { return dig(c, "rule", "origin") == "user-agent" })
		for i := range v {
			v[i] = l.clean(v[i])
		}
		v = slices.DeleteFunc(v, func(c any) bool { m, _ := c.(map[string]any); return len(m) == 1 && m["pseudoType"] != nil })
		if len(v) > 0 && (dig(v[0], "name") != nil && dig(v[0], "x") != nil || dig(v[0], "used") != nil || dig(v[0], "source") != nil) {
			slices.SortFunc(v, func(a, b any) int {
				return strings.Compare(strings.Join(lines(a, ""), ""), strings.Join(lines(b, ""), ""))
			})
		}
		return v
	case map[string]any:
		for _, k := range []string{"id", "sessionId", "ownerNode", "frameId", "originTreeScopeNodeId", "timestamp"} {
			delete(v, k)
		}
		if v["startLine"] != nil && v["length"] == nil {
			return fmt.Sprintf("%v:%v-%v:%v", v["startLine"], v["startColumn"], v["endLine"], v["endColumn"])
		}
		for k := range v {
			if strings.HasPrefix(k, "node") { // sizes, not ids
				continue
			}
			v[k] = l.clean(v[k])
			if list, ok := v[k].([]any); ok && k == "computedStyle" {
				slices.SortFunc(list, func(a, b any) int {
					return strings.Compare(fmt.Sprint(dig(a, "name")), fmt.Sprint(dig(b, "name")))
				})
			}
			if list, ok := v[k].([]any); ok && len(list) == 0 { // most have many of these
				delete(v, k)
			}
		}
		return v
	case float64:
		if l.coarse {
			return math.Round(v*100) / 100
		}
		return v
	case string:
		if short := l.ids[v]; short != "" {
			return short
		}
		if a, b, ok := strings.Cut(v, "."); ok && a != "" && b != "" && strings.Trim(a+b, "0123456789") == "" && len(a) > 2 {
			return "inline " + b
		}
		return strings.ReplaceAll(position.ReplaceAllString(v, ""), l.site, "SITE")
	}
	return v
}

// lines is JSON where what is short stands in one line.
func lines(v any, indent string) []string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v)
	if s := strings.TrimSpace(b.String()); len(s)+len(indent) < 120 {
		return []string{indent + s}
	}
	var out []string
	add := func(before string, v any) {
		l := lines(v, indent+" ")
		l[0] = indent + " " + before + strings.TrimSpace(l[0])
		out = append(out, l...)
	}
	switch v := v.(type) {
	case []any:
		for _, c := range v {
			add("", c)
		}
		return append(append([]string{indent + "["}, out...), indent+"]")
	case map[string]any:
		var keys []string
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			add(k+": ", v[k])
		}
		return append(append([]string{indent + "{"}, out...), indent+"}")
	}
	return []string{indent + strings.TrimSpace(b.String())}
}

var styledPage = map[string]string{"/styles.css": "/* linked */\n.linked { color: rgb(1, 2, 3) }\n@media print { .linked { color: red } }\n", "/": `<!doctype html>
<html><head>
<link rel="stylesheet" href="styles.css">
<style>/* first */
  body { margin: 1px 2px; font: 12px/1.5 Arial }
  .a, div.b > span , p{
    color : Red ;  /* why */
    /* background: blue; */
    /* only words */
    colr: green;
    width: 12bogus;
    border: 1px solid blue !important;
    --x: { a; b };
    margin-left:3px
  }
  @media screen and (min-width: 10px)  {
    @supports (display: grid) { #t{ display:block;} }
    @layer base { #t { opacity: .5 } }
  }
  @layer base, top;
  #t:hover { color: blue }
  .a::before { content: "é€😀"; color: green } .a.c { color: teal }
  .empty {}
  .a { & .in, &.a { top: 0; .q & { left: 0 } left: 1px; } bottom: 0; @media all { right: 0 } }
  @keyframes k { from { left: 0 } 50%, to { left: 10px; } }
  @property --p { syntax: "<length>"; inherits: false; initial-value: 1px }
  @scope (.a) to (.lim) { span { z-index: 1 } }
  @container box (min-width: 1px) { .a { z-index: 2 } }
  @starting-style { .a { opacity: 0 } }
  bad$sel { color: red }
  @font-face { font-family: F; src: url(x) }
  .a { animation: k 1s -.5s paused linear; background: url(a.png) no-repeat, red; padding: var(--q); --q: 4px }
</style>
</head><body>
<p class="a c" id=t style="color: green; margin: 0 auto">é text <span class=in>in</span></p>
<div style="width: 200px; background: #abc"><b class=a>b</b></div>
<table id=tb width=100 bgcolor=red><tr><td>x</td></tr></table>
<style>.a{z-index:7}</style>
</body></html>
`}

func TestMatchedStyles(t *testing.T) {
	stylesLike(t, "styles", styledPage,
		`CSS.enable`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#t"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$.in"}`,
		`CSS.getInlineStylesForNode {"nodeId":"$#tb"}`,
		`CSS.getComputedStyleForNode {"nodeId":"$#t"}`,
		`CSS.getPlatformFontsForNode {"nodeId":"$#t"}`,
		`CSS.getBackgroundColors {"nodeId":"$#t"}`,
		`CSS.getBackgroundColors {"nodeId":"$b"}`,
		`CSS.getLayersForNode {"nodeId":"$#t"}`,
		`CSS.getEnvironmentVariables`,
		`CSS.getAnimatedStylesForNode {"nodeId":"$#t"}`,
		`CSS.getLonghandProperties {"shorthandName":"margin","value":"1px 2px"}`,
		`CSS.getLonghandProperties {"shorthandName":"background","value":"red"}`,
		`CSS.getLonghandProperties {"shorthandName":"color","value":"red"}`,
		`CSS.resolveValues {"nodeId":"$#t","values":["1em","calc(1px + 2px)"]}`,
		`CSS.resolveValues {"nodeId":"$b","propertyName":"width","values":["50%","2em","var(--p)","red"]}`,
	)
}

func TestEditedStyles(t *testing.T) {
	stylesLike(t, "styleedits", styledPage,
		`CSS.enable`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S3:7","range":{"startLine":1,"startColumn":8,"endLine":1,"endColumn":47},"text":" margin: 3px; color: blue "}]}`,
		`CSS.getStyleSheetText {"styleSheetId":"Sstyles.css"}`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S3:7","range":{"startLine":1,"startColumn":8,"endLine":1,"endColumn":9},"text":"x:y"}]}`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S3:7","range":{"startLine":1,"startColumn":8,"endLine":1,"endColumn":34},"text":" margin: 3px } b { "}]}`,
		`CSS.setRuleSelector {"styleSheetId":"S3:7","range":{"startLine":19,"startColumn":2,"endLine":19,"endColumn":8},"selector":".empty, p"}`,
		`CSS.setRuleSelector {"styleSheetId":"S3:7","range":{"startLine":19,"startColumn":2,"endLine":19,"endColumn":11},"selector":"b$d"}`,
		`CSS.addRule {"styleSheetId":"Sstyles.css","ruleText":"p { color: red }","location":{"startLine":0,"startColumn":0,"endLine":0,"endColumn":0}}`,
		`CSS.addRule {"styleSheetId":"Sstyles.css","ruleText":"p { color: red","location":{"startLine":0,"startColumn":0,"endLine":0,"endColumn":0}}`,
		`CSS.setMediaText {"styleSheetId":"S3:7","range":{"startLine":12,"startColumn":9,"endLine":12,"endColumn":37},"text":"screen and (max-width: 20em)"}`,
		`CSS.forcePseudoState {"nodeId":"$#t","forcedPseudoClasses":["hover"]}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#t"}`,
		`CSS.setEffectivePropertyValueForNode {"nodeId":"$#t","propertyName":"margin-left","value":"7px"}`,
		`CSS.getInlineStylesForNode {"nodeId":"$#t"}`,
		`CSS.setEffectivePropertyValueForNode {"nodeId":"$b","propertyName":"left","value":"7px"}`,
		`CSS.getStyleSheetText {"styleSheetId":"S3:7"}`,
		`CSS.getLocationForSelector {"styleSheetId":"S3:7","selectorText":"body"}`,
		`CSS.getLocationForSelector {"styleSheetId":"S3:7","selectorText":"nobody"}`,
		`CSS.getStyleSheetText {"styleSheetId":"nothing"}`,
	)
}

func TestStylesOfTrees(t *testing.T) {
	stylesLike(t, "sheets", map[string]string{
		"/a.css": "@import url(b.css) layer(low) screen;\n.x { color: red }\n.never { color: red }\n",
		"/b.css": ".x { color: blue; top: 1px }",
		"/frame": "<!doctype html><style>u { left: 3px }</style><u>u</u>",
		"/": `<!doctype html>
<link rel=stylesheet href=a.css media="(min-width: 5px)" title=t>
<style>x-y::part(p) { color: teal } x-y { left: 1px } ::selection { color: red } .g { font: inherit; display: grid !important }
/*# sourceURL=named.css */</style>
<x-y class=x>slotted</x-y>
<table class=g align=center border=2 cellspacing=3 bgcolor=#ff0><tr valign=top height=5><td nowrap width=20%>c</table>
<ul><li id=li>one</ul>
<iframe src=/frame></iframe>
<script>onload = () => {
const host = document.querySelector("x-y"), root = host.attachShadow({mode: "open"});
root.innerHTML = "<style>:host { top: 0 } :host(.x) i { top: 1px } ::slotted(*) { top: 2px }</style><i part=p>i</i><slot></slot>";
window.s = new CSSStyleSheet(); s.replaceSync("i { top: 3px; }\n"); root.adoptedStyleSheets = [s];
}</script>`},
		`CSS.enable`,
		`CSS.getMatchedStylesForNode {"nodeId":"$x-y"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$.g"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$tr"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$td"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#li"}`,
		`CSS.getInlineStylesForNode {"nodeId":"$iframe"}`,
		`CSS.getMediaQueries`,
		`CSS.getLayersForNode {"nodeId":"$x-y"}`,
		`CSS.startRuleUsageTracking`,
		`CSS.stopRuleUsageTracking`,
		`CSS.stopRuleUsageTracking`,
		`run s.insertRule("i { left: 0 }")`,
		`run document.querySelector("style").append("b { top: 0 }")`,
		`run document.querySelector("link").remove()`,
		`run document.body.append(Object.assign(document.createElement("style"), {textContent: "q {}"}))`,
		`CSS.disable`,
		`CSS.getMediaQueries`,
	)
}

// Rules for highlights: those of an element, and of the elements around it.
func TestStylesOfHighlights(t *testing.T) {
	stylesLike(t, "marks", map[string]string{
		"/": `<!doctype html>
<style>::highlight(all) { color: red } #out::highlight(found) { background-color: yellow; color: green } #out::highlight(*) { color: teal }
#in::highlight(found) { color: blue } #in::selection { color: navy } #out::target-text { color: red } #in::spelling-error { color: lime } #in::grammar-error, #out::search-text { color: gold }
</style><div id=out><p id=in>some text</p></div>
<script>const r = new Range(); r.selectNodeContents(document.getElementById("in")); CSS.highlights.set("found", new Highlight(r))</script>`},
		`CSS.enable`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#in"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#out"}`,
	)
}

// Styles of nodes that are in no document, and of the next one.
func TestStylesAfterChanges(t *testing.T) {
	at := site(t, map[string]string{"/": `<style>p { top: 1px }</style><p id=p>p</p>`, "/next": `<style>q { top: 2px }</style><q>q</q>`})
	o := newOwn(t, at+"/")
	o.do("DOM.enable", "")
	o.do("DOM.getDocument", `{"depth":-1}`)
	o.do("CSS.enable", "")
	id := o.s.Nodes().Known(o.b.page.Doc.First("p"))
	params := fmt.Sprintf(`{"nodeId":%d}`, id)
	o.do("CSS.forcePseudoState", fmt.Sprintf(`{"nodeId":%d,"forcedPseudoClasses":["hover","focus"]}`, id))
	if got := strings.Join(o.do("CSS.getMatchedStylesForNode", params), "\n"); !strings.Contains(got, "top: 1px") {
		t.Error(got)
	}
	o.run(`window.p = document.querySelector("p"); p.remove()`)
	for _, m := range []string{"getMatchedStylesForNode", "getComputedStyleForNode", "getInlineStylesForNode", "getPlatformFontsForNode", "getBackgroundColors", "getAnimatedStylesForNode", "getLayersForNode"} {
		for _, params := range []string{params, `{"nodeId":12345}`, `{}`, `{"nodeId":1}`} {
			if got := strings.Join(o.do("CSS."+m, params), "\n"); !strings.Contains(got, `"error"`) && params != `{"nodeId":1}` {
				t.Errorf("%s %s: %s", m, params, got)
			}
		}
	}
	o.b.shown = o.s.Shows
	got := strings.Join(o.do("Page.navigate", fmt.Sprintf(`{"url":%q}`, at+"/next")), "\n")
	for end := time.Now().Add(5 * time.Second); !strings.Contains(got, "CSS.styleSheetAdded") && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		o.b.tick()
		got += strings.Join(o.take(), "\n")
	}
	if !strings.Contains(got, "CSS.styleSheetAdded") {
		t.Error(got)
	}
	if got := strings.Join(o.do("CSS.disable", ""), "\n"); strings.Contains(got, `"error"`) {
		t.Error(got)
	}
}

// After a reload the client forgets the sheets it knows at Page.frameNavigated, so those
// of the new page come later. The rules that are used go on being counted.
func TestSheetsAfterReload(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<link rel=stylesheet href=a.css><p class=used>text</p>`, "/a.css": ".used { color: red }\n.never { color: blue }\n"})+"/")
	c := newTalker(t, b)
	for _, m := range []string{"Page.enable", "DOM.enable", "CSS.enable", "CSS.startRuleUsageTracking"} {
		c.must(m, "{}")
	}
	before := len(c.said())
	b.Reload(false)
	b.tick()
	got := c.ask("CSS.takeCoverageDelta", "{}")
	if !regexp.MustCompile(`"startOffset":0\b`).MatchString(got) || strings.Count(got, `"used":true`) != 1 {
		t.Errorf("rules used: %s", got)
	}
	navigated, added := -1, -1
	for i, e := range c.said()[before:] {
		if strings.HasPrefix(e, `{"method":"Page.frameNavigated"`) {
			navigated = i
		}
		if strings.HasPrefix(e, `{"method":"CSS.styleSheetAdded"`) && added < 0 {
			added = i
		}
	}
	if navigated < 0 || added < navigated {
		t.Errorf("the page came as event %d and its sheet as %d", navigated, added)
	}
}

// Several trees with the same sheets of scripts, in different orders. Chromium tells of
// several new sheets in the order of a hash table, so there is one at a time.
func TestStylesOfSharedSheets(t *testing.T) {
	stylesLike(t, "shared", map[string]string{
		"/": `<!doctype html><x-a id=a></x-a><x-a id=b><b id=slotted>s</b></x-a><i id=out>out</i>
<script>
const one = new CSSStyleSheet(), two = new CSSStyleSheet(); window.one = one; document.adoptedStyleSheets = [one];
one.replaceSync("i { top: 1px } :host { left: 1px } @media (min-width: 1px) { i { color: red } } @layer x { i { right: 0 } }");
two.replaceSync("i { top: 2px } @layer y, x; @layer y { i { right: 1px } }");
window.go = () => { for (const [id, l] of [["a", [one, two]], ["b", [two, one]]]) {
	const root = document.getElementById(id).attachShadow({mode: "open"});
	root.innerHTML = "<i>in</i><slot></slot>"; root.adoptedStyleSheets = l;
	window[id] = root;
} }
</script>`},
		`CSS.enable`,
		`run go()`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#b"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$>>>a.firstChild"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$>>>b.firstChild"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#out"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#slotted"}`,
		`CSS.getMediaQueries`,
		`CSS.getLayersForNode {"nodeId":"$#b"}`,
		`run b.adoptedStyleSheets = []`,
		`run one.replaceSync("i { top: 5px }")`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#out"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$>>>a.firstChild"}`,
		`run a.adoptedStyleSheets = [two]`,
		`run document.adoptedStyleSheets = []`,
	)
}
