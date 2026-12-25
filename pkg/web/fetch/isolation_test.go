package fetch

import (
	"net/http"
	"net/url"
	"testing"
)

// The values are those of Chromium's header-parsing tests for the two headers.
func TestEmbedderPolicy(t *testing.T) {
	for _, c := range []struct {
		values []string
		want   string
	}{
		{[]string{"require-corp"}, RequireCORP},
		{[]string{" require-corp "}, RequireCORP},
		{[]string{"require-corp; foo=bar"}, RequireCORP},
		{[]string{"require-corp;require-corp"}, RequireCORP},
		{[]string{`require-corp; report-to="data:`, `"`}, RequireCORP},
		{[]string{`require-corp; a=1; b=-2.5; c=?0; d=:AA==:; e="x\"y"`}, RequireCORP},
		{[]string{"credentialless"}, Credentialless},
		{nil, ""},
		{[]string{""}, ""},
		{[]string{"unsafe-none"}, ""},
		{[]string{"Require-corp"}, ""},
		{[]string{"require-corp;"}, ""},
		{[]string{"\vrequire-corp\v"}, ""},
		{[]string{`"require-corp"`}, ""},
		{[]string{":cmVxdWlyZS1jb3Jw:"}, ""},
		{[]string{"require-corp;\tfoo=bar"}, ""},
		{[]string{"require-corp ;foo=bar"}, ""},
		{[]string{"require-corp; foo=bar;"}, ""},
		{[]string{"require-corp; foo=1.2345"}, ""},
		{[]string{"require-corp require-corp"}, ""},
		{[]string{"require-corp,require-corp"}, ""},
		{[]string{"require-corp", "require-corp"}, ""},
		{[]string{"", "require-corp"}, ""},
	} {
		if got := EmbedderPolicy(http.Header{"Cross-Origin-Embedder-Policy": c.values}); got != c.want {
			t.Errorf("%q is %q, want %q", c.values, got, c.want)
		}
	}
	for v, want := range map[string]string{"same-origin": "same-origin", "same-origin-allow-popups; report-to=\"x\"": "same-origin-allow-popups",
		"noopener-allow-popups": "noopener-allow-popups", "unsafe-none": "", "Same-Origin": "", "same-origin;": ""} {
		if got := OpenerPolicy(http.Header{"Cross-Origin-Opener-Policy": {v}}); got != want {
			t.Errorf("%q is %q, want %q", v, got, want)
		}
	}
}

func TestCheckResource(t *testing.T) {
	const page = "https://www.a.test"
	for _, c := range []struct {
		corp, at, origin, policy string
		navigates, credentials   bool
		want                     string
	}{
		{"", "https://b.test/x", page, "", false, true, ""},
		{"same-origin", "https://www.a.test/x", page, "", false, true, ""},
		{"same-origin", "https://a.test/x", page, "", false, true, NotSameOrigin},
		{"same-origin", "https://b.test/x", "", "", false, true, ""},
		{"same-site", "https://a.test/x", page, "", false, true, ""},
		{"same-site", "https://b.test/x", page, "", false, true, NotSameSite},
		{"same-site", "https://a.test/x", "http://www.a.test", "", false, true, NotSameSite},
		{"same-site", "http://a.test/x", "http://www.a.test", "", false, true, ""},
		{"same-site", "http://127.0.0.1:81/x", "http://127.0.0.1", "", false, true, NotSameSite},
		{"cross-origin", "https://b.test/x", page, RequireCORP, false, true, ""},
		{"Same-Origin", "https://b.test/x", page, "", false, true, ""},
		{"", "https://b.test/x", page, RequireCORP, false, false, NotSameOriginByCOEP},
		{"nonsense", "https://b.test/x", page, RequireCORP, false, false, NotSameOriginByCOEP},
		{"", "https://www.a.test/x", page, RequireCORP, false, true, ""},
		{"", "https://b.test/x", page, Credentialless, false, false, ""},
		{"", "https://b.test/x", page, Credentialless, false, true, NotSameOriginByCOEP},
		{"same-origin", "https://b.test/x", page, Credentialless, false, false, NotSameOrigin},
		{"", "https://b.test/x", page, Credentialless, true, false, NotSameOriginByCOEP},
		{"same-origin", "https://b.test/x", page, "", true, true, ""},
		{"", "https://b.test/x", "null", RequireCORP, false, false, NotSameOriginByCOEP},
	} {
		h := http.Header{}
		if c.corp != "" {
			h.Set("Cross-Origin-Resource-Policy", c.corp)
		}
		u, _ := url.Parse(c.at)
		got := ""
		if err := CheckResource(h, u, c.origin, c.policy, c.navigates, c.credentials); err != nil {
			got = err.(*BlockedError).Reason
		}
		if got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
