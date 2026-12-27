package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// Components with equal style elements share what is worked out for them, but an
// edit in one of them stays there. A constructed sheet that two adopted is one.
func TestEditOfOneOfTwins(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<x-a></x-a><x-a></x-a><y-a></y-a><y-a></y-a><script>
for (const h of document.querySelectorAll("x-a")) h.attachShadow({mode: "open"}).innerHTML = "<style>:host { display: block } i { color: red; top: 1px }</style><i>one</i>";
const s = new CSSStyleSheet(); s.replaceSync("i { color: red; top: 1px }");
for (const h of document.querySelectorAll("y-a")) { const r = h.attachShadow({mode: "open"}); r.innerHTML = "<i>two</i>"; r.adoptedStyleSheets = [s]; }
</script>`})+"/")
	c := newTalker(t, b)
	for _, m := range []string{"Page.enable", "DOM.enable", "CSS.enable"} {
		c.must(m, "{}")
	}
	ask := func(method, params string, out any) {
		t.Helper()
		if err := json.Unmarshal([]byte(c.ask(method, params)), out); err != nil {
			t.Fatal(method, err)
		}
	}
	// colors are those of the four, and sheets where the rule of each is.
	type matched struct {
		MatchedCSSRules []struct {
			Rule struct {
				Origin       string
				StyleSheetID string `json:"styleSheetId"`
				Style        struct {
					CSSText string `json:"cssText"`
					Range   json.RawMessage
				}
			}
		}
	}
	var ids []int
	c.ask("DOM.getDocument", `{"depth":0}`)
	for i := range 4 {
		var got struct {
			Result struct {
				ObjectID string `json:"objectId"`
			}
		}
		ask("Runtime.evaluate", fmt.Sprintf(`{"expression":"document.querySelectorAll('x-a,y-a')[%d].shadowRoot.querySelector('i')"}`, i), &got)
		var node struct {
			NodeID int `json:"nodeId"`
		}
		ask("DOM.requestNode", fmt.Sprintf(`{"objectId":%q}`, got.Result.ObjectID), &node)
		ids = append(ids, node.NodeID)
	}
	// The rules of a sheet that two adopted are only found for one of these yet, so it is
	// there once.
	look := func() (colors, sheets []string, ranges []json.RawMessage) {
		t.Helper()
		for i, id := range ids {
			var got struct {
				Result struct{ Value string }
			}
			ask("Runtime.evaluate", fmt.Sprintf(`{"expression":"getComputedStyle(document.querySelectorAll('x-a,y-a')[%d].shadowRoot.querySelector('i')).color"}`, i), &got)
			colors = append(colors, got.Result.Value)
			var m matched
			ask("CSS.getMatchedStylesForNode", fmt.Sprintf(`{"nodeId":%d}`, id), &m)
			for _, r := range m.MatchedCSSRules {
				if r.Rule.Origin == "regular" {
					sheets, ranges = append(sheets, r.Rule.StyleSheetID), append(ranges, r.Rule.Style.Range)
				}
			}
		}
		if len(sheets) != 3 || len(colors) != 4 {
			t.Fatalf("sheets %q colors %q", sheets, colors)
		}
		return colors, sheets, ranges
	}
	const red, blue, green = "rgb(255, 0, 0)", "rgb(0, 0, 255)", "rgb(0, 128, 0)"
	colors, sheets, ranges := look()
	if !slices.Equal(colors, []string{red, red, red, red}) || sheets[0] == sheets[1] || sheets[0] == "" || slices.Contains(sheets[:2], sheets[2]) {
		t.Fatalf("at first: %q in %q", colors, sheets)
	}
	edit := func(i int, text string, want ...string) {
		t.Helper()
		c.ask("CSS.setStyleTexts", fmt.Sprintf(`{"edits":[{"styleSheetId":%q,"range":%s,"text":%q}]}`, sheets[i], ranges[i], text))
		is, in, at := look()
		if ranges = at; !slices.Equal(is, want) || !slices.Equal(in, sheets) {
			t.Errorf("after %q in %d: %q in %q, want %q in %q", text, i, is, in, want, sheets)
		}
	}
	edit(1, " color: blue; top: 1px ", red, blue, red, red)
	edit(2, " color: green; top: 1px ", red, blue, green, green)
	edit(0, " color: blue; top: 1px ", blue, blue, green, green) // they are equal again
	edit(1, " color: red; top: 1px ", blue, red, green, green)   // as undo does
}
