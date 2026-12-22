package fetch

import (
	"net/url"
	"testing"
)

func TestParseReferrerPolicy(t *testing.T) {
	cases := map[string]string{
		"origin":                        "origin",
		"  Origin ":                     "origin",
		"no-referrer, bogus-new-policy": "no-referrer",
		"unsafe-url, strict-origin":     "strict-origin",
		"never":                         "no-referrer",
		"always":                        "unsafe-url",
		"default":                       "strict-origin-when-cross-origin",
		"origin-when-crossorigin":       "origin-when-cross-origin",
		"":                              "",
		"nonsense":                      "",
	}
	for in, want := range cases {
		if got := ParseReferrerPolicy(in); got != want {
			t.Errorf("ParseReferrerPolicy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReferrerForPolicy(t *testing.T) {
	ref, _ := url.Parse("https://user:pw@accounts.google.com/v3/signin/identifier?x=1#frag")
	same, _ := url.Parse("https://accounts.google.com/_/batchexecute")
	cross, _ := url.Parse("https://www.gstatic.com/a.js")
	down, _ := url.Parse("http://accounts.google.com/x")
	const full = "https://accounts.google.com/v3/signin/identifier?x=1"
	const origin = "https://accounts.google.com/"
	cases := []struct {
		policy            string
		same, cross, down string
	}{
		{"", full, origin, ""},
		{"strict-origin-when-cross-origin", full, origin, ""},
		{"origin", origin, origin, origin},
		{"no-referrer", "", "", ""},
		{"unsafe-url", full, full, full},
		{"same-origin", full, "", ""},
		{"strict-origin", origin, origin, ""},
		{"origin-when-cross-origin", full, origin, origin},
		{"no-referrer-when-downgrade", full, full, ""},
	}
	for _, c := range cases {
		if got := ReferrerForPolicy(c.policy, ref, same); got != c.same {
			t.Errorf("%q same-origin = %q, want %q", c.policy, got, c.same)
		}
		if got := ReferrerForPolicy(c.policy, ref, cross); got != c.cross {
			t.Errorf("%q cross-origin = %q, want %q", c.policy, got, c.cross)
		}
		if got := ReferrerForPolicy(c.policy, ref, down); got != c.down {
			t.Errorf("%q downgrade = %q, want %q", c.policy, got, c.down)
		}
	}
	about, _ := url.Parse("about:blank")
	if got := ReferrerForPolicy("unsafe-url", about, same); got != "" {
		t.Errorf("about:blank referrer = %q", got)
	}
}
