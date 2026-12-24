package content

import (
	"testing"
	"time"
)

// The cases are Chromium's ParseHTTPRefresh's.
func TestParseRefresh(t *testing.T) {
	for _, c := range []struct {
		in    string
		delay time.Duration
		to    string
		ok    bool
	}{
		{"0;url=/a", 0, "/a", true}, {" 5 ; URL = 'b c' tail", 5 * time.Second, "b c", true}, {"1.9;/d", time.Second, "/d", true},
		{"3", 3 * time.Second, "", true}, {"3;", 3 * time.Second, "", true}, {"2 url=x", 2 * time.Second, "x", true},
		{`0,url="it's"`, 0, "it's", true}, {"0;url='open", 0, "open", true}, {"0;urls", 0, "urls", true},
		{"1.2.3;z", time.Second, "z", true}, {"", 0, "", false}, {";url=/a", 0, "", false}, {"-1;url=/a", 0, "", false}, {"x;url=/a", 0, "", false},
	} {
		if d, to, ok := parseRefresh(c.in); d != c.delay || to != c.to || ok != c.ok {
			t.Errorf("%q: %v %q %v, want %v %q %v", c.in, d, to, ok, c.delay, c.to, c.ok)
		}
	}
}
