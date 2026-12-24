package dom

import "testing"

// The parser drops one newline at the start of a <pre>, <listing> and
// <textarea> (HTML §13.2.6.4.7).
func TestPreDropsItsFirstNewline(t *testing.T) {
	for _, c := range [][3]string{
		{"pre", "<pre>\nabc</pre>", "abc"},
		{"pre", "<html><body><pre style=\"a\">\nabc</pre>", "abc"},
		{"pre", "<!doctype html><pre>\n\nabc</pre>", "\nabc"},
		{"pre", "<!doctype html><pre>\n<b>abc</b></pre>", "abc"},
		{"pre", "<html><body><pre>\n{&#34;a&#34;:1}</pre></body></html>", `{"a":1}`},
		{"pre", "<html><body><pre>\r\na\r\nb</pre></body></html>", "a\nb"},
		{"pre", "<html><body><pre>\n<b>a</b></pre></body></html>", "a"},
		{"listing", "<!doctype html><listing>\nabc</listing>", "abc"},
		{"textarea", "<!doctype html><textarea>\nabc</textarea>", "abc"},
	} {
		d, err := ParseString(c[1])
		if err != nil {
			t.Fatal(err)
		}
		if got := d.First(c[0]).TextContent(); got != c[2] {
			t.Errorf("%q: %q, want %q", c[1], got, c[2])
		}
	}
}
