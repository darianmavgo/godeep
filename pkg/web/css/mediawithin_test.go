package css

import "testing"

// Conditions of @media rules in one another must all hold, also where one is
// a list or begins with a kind of screen.
func TestMediaWithinMedia(t *testing.T) {
	for _, c := range []struct {
		sheet string
		w     float64
		on    bool
	}{
		{`@media (min-width:64rem){@media not all and (min-width:80rem){a{color:red}}}`, 1100, true},
		{`@media (min-width:64rem){@media not all and (min-width:80rem){a{color:red}}}`, 1280, false},
		{`@media (min-width:64rem){@media not all and (min-width:80rem){a{color:red}}}`, 900, false},
		{`@media (min-width:1000px){@media (max-width:500px),screen{a{color:red}}}`, 900, false},
		{`@media print,(min-width:1000px){@media screen{@media (max-width:1200px){a{color:red}}}}`, 1100, true},
		{`@media print,(min-width:1000px){@media screen{@media (max-width:1200px){a{color:red}}}}`, 1300, false},
	} {
		order := 0
		rules := Parse(c.sheet, 0, &order)
		if len(rules) != 1 {
			t.Fatalf("%s: %d rules", c.sheet, len(rules))
		}
		if got := EvalMediaFor(rules[0].Media, c.w, 800, false); got != c.on {
			t.Errorf("%s at %v: %v", c.sheet, c.w, got)
		}
	}
}
