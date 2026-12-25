package content

import "testing"

func TestHardWrapped(t *testing.T) {
	for _, c := range []struct {
		text string
		cols int
		want string
	}{
		{"", 5, ""},
		{"abcde", 5, "abcde"},
		{"abcdefghijkl", 5, "abcde\nfghij\nkl"},
		{"ab cd ef", 5, "ab cd \nef"},
		{"ab cdefg", 5, "ab \ncdefg"},
		{"a\n\nbcdefgh", 5, "a\n\nbcdef\ngh"},
		{"abcde   ", 5, "abcde   "},
		{"éééééé", 5, "ééééé\né"},
	} {
		if got := hardWrapped(c.text, c.cols); got != c.want {
			t.Errorf("%q in %d columns: %q, want %q", c.text, c.cols, got, c.want)
		}
	}
}
