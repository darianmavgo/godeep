package css

import (
	"image/color"
	"testing"

	"godeep/pkg/web/dom"
)

func controlStyle(t *testing.T, html, id string, state dom.State) *Style {
	t.Helper()
	doc, err := dom.ParseString(html)
	if err != nil {
		t.Fatal(err)
	}
	n := doc.ByID(id)
	n.State |= state
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	if st := doc.First("style"); st != nil {
		rules = append(rules, Parse(st.TextContent(), OriginAuthor, &order)...)
	}
	st := Apply(doc, rules)[n]
	if st == nil {
		t.Fatalf("%s has no style", id)
	}
	return st
}

func TestAccentColorIsInherited(t *testing.T) {
	st := controlStyle(t, `<div style="accent-color:#123456"><input id=x type=checkbox></div>`, "x", 0)
	if want := (color.NRGBA{0x12, 0x34, 0x56, 255}); st.Accent != want {
		t.Errorf("accent is %v", st.Accent)
	}
	st = controlStyle(t, `<div style="resize:none"><textarea id=x></textarea></div>`, "x", 0)
	if st.Resize == "none" {
		t.Error("resize is inherited")
	}
}

// What the attributes of a rule do to it.
func TestRuleAttributes(t *testing.T) {
	st := controlStyle(t, `<hr id=x color=red width=50 size=6>`, "x", 0)
	red := color.NRGBA{255, 0, 0, 255}
	if st.Background != red || st.BorderStyles[0].String() != "solid" || st.BorderColors[0] != red || st.Width.Value != 50 || st.Height.Value != 4 {
		t.Errorf("%v %v %v %v %v", st.Background, st.BorderStyles, st.BorderColors, st.Width, st.Height)
	}
}

func TestIndeterminate(t *testing.T) {
	html := `<style>input:indeterminate{width:77px}</style><input id=x type=checkbox>`
	if w := controlStyle(t, html, "x", dom.Mixed).Width.Value; w != 77 {
		t.Errorf("width %v", w)
	}
}
