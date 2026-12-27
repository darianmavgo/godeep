package content

import "testing"

func TestTextEnd(t *testing.T) {
	for _, c := range []struct {
		parts     []string
		line, col int
	}{{nil, 0, 0}, {[]string{""}, 1, 1}, {[]string{"ab"}, 1, 3}, {[]string{"ab\n"}, 2, 1}, {[]string{"ab\nc", "d", "\n\n\U0001F600x"}, 4, 4}} {
		var e textEnd
		for _, s := range c.parts {
			e.add(s)
		}
		if e.line != c.line || e.col != c.col {
			t.Errorf("%q ends at %d:%d, not %d:%d", c.parts, e.line, e.col, c.line, c.col)
		}
	}
}
