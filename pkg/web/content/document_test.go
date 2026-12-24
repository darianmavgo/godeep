package content

import (
	"strings"
	"testing"
)

func TestMarkup(t *testing.T) {
	const url = "https://example.com/a/file"
	for _, c := range []struct {
		ct, body, want string
		shown          bool
	}{
		{"text/html", "<p>x", "", true},
		{"text/plain; charset=utf-8", "a <b> & c", `pre-wrap;">` + "\na &lt;b&gt; &amp; c</pre></body>", true},
		{"application/vnd.api+json", `{"a":1}`, "{&#34;a&#34;:1}</pre><div class=\"json-formatter-container\">", true},
		{"text/javascript", "alert(1)", "alert(1)</pre>", true},
		{"application/rss+xml", "<rss/>", "&lt;rss/&gt;</pre>", true},
		{"image/svg+xml", "<svg></svg>", "", true},
		{"text/xml", `<html xmlns="http://www.w3.org/1999/xhtml"/>`, "", true},
		{"image/png", "", `<title>file</title>`, true},
		{"", "<!doctype html><p>x", "", true},
		{"", "just text", "just text</pre>", true},
		{"", "%PDF-1.7", "", false},
		{"text/csv", "a,b", "", false},
		{"application/zip", "PK", "", false},
	} {
		m, ok := Markup(c.ct, url, []byte(c.body))
		if ok != (c.want != "") || !strings.Contains(m, c.want) {
			t.Errorf("%q %q: %v, %q", c.ct, c.body, ok, m)
		}
		if got := Shown(c.ct, []byte(c.body)); got != c.shown {
			t.Errorf("%q %q: shown %v", c.ct, c.body, got)
		}
	}
}
