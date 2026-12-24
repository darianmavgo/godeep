package css

import (
	"strings"
	"testing"
)

// Any property with any number of words is kept or dropped, never a panic.
func TestRestOfAnyLength(t *testing.T) {
	names := ComputedNames()
	for name := range restSides {
		names = append(names, name)
	}
	for name := range restLines {
		names = append(names, name)
	}
	for name := range aliases {
		names = append(names, name)
	}
	for _, name := range names {
		for _, val := range []string{"", " ", "1px", "1px 2px", "1px 2px 3px", "1px 2px 3px 4px", "1px 2px 3px 4px 5px", "red", "none", "inherit", "var(--x)", "a, b", "url(", "\"", "0 / 1"} {
			order := 0
			parseRule(name+":"+val, &order)
			st := Initial()
			st.valueOf(name, val+" ")
		}
	}
	order := 0
	_, rest := parseRule("scroll-margin: 5px 6px 7px", &order)
	var got []string
	for _, d := range rest {
		got = append(got, d.Value)
	}
	if s := strings.Join(got, " "); s != "5px 6px 7px 6px" {
		t.Errorf("scroll-margin: %s", s)
	}
}
