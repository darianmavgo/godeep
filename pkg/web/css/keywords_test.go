package css

import "testing"

func TestWrongKeywords(t *testing.T) {
	for _, c := range [][3]string{
		{"text-align", "right", "text-align:right;text-align:khtml"}, {"text-align", "center", "text-align:left;text-align: CENTER "},
		{"text-transform", "uppercase", "text-transform:uppercase;text-transform:full-width"}, {"visibility", "hidden", "visibility:hidden;visibility:none"},
		{"overflow-y", "hidden", "overflow:auto hidden"}, {"overflow-x", "auto", "overflow:auto hidden"},
		{"overflow-x", "scroll", "overflow:scroll;overflow:auto none"}, {"float", "left", "--f:left;float:right;float:var(--f)"},
		{"list-style-position", "inside", "list-style:square INSIDE"}, {"list-style-position", "inside", "--p:inside;list-style:var(--p) square"},
		{"list-style-position", "outside", "list-style:inside;list-style:none"},
		{"box-sizing", "border-box", "box-sizing:border-box;box-sizing:padding-box"},
	} {
		st := styleOf(t, c[2])
		if got := st.Computed(c[0], nil); got != c[1] {
			t.Errorf("%s: %s is %q, want %q", c[2], c[0], got, c[1])
		}
	}
}
