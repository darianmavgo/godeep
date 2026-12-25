package fetch

import (
	"net/url"
	"strings"
	"testing"
)

func TestCSPTrustedTypes(t *testing.T) {
	self, _ := url.Parse("https://a.test/")
	may := func(policy, name string, again bool) bool {
		blocked, _ := ParseCSP(policy, self).AllowPolicy(name, again)
		return blocked == nil
	}
	for _, c := range []struct {
		policy, name string
		again, want  bool
	}{
		{"script-src 'self'", "x", true, true}, {"trusted-types", "x", false, false}, {"trusted-types 'none'", "x", false, false},
		{"trusted-types x y", "x", false, true}, {"trusted-types x y", "z", false, false}, {"trusted-types x", "x", true, false},
		{"trusted-types x 'allow-duplicates'", "x", true, true}, {"trusted-types *", "z", false, true},
	} {
		if got := may(c.policy, c.name, c.again); got != c.want {
			t.Errorf("%s: %s again %v: %v", c.policy, c.name, c.again, got)
		}
	}
	if !ParseCSP("require-trusted-types-for 'script'", self).TrustedTypes() || ParseCSP("trusted-types x", self).TrustedTypes() {
		t.Error("TrustedTypes")
	}
	if got := Sample(strings.Repeat("a", 39) + "😀b"); got != strings.Repeat("a", 39) {
		t.Errorf("%q", got) // no half of a character
	}
	if got := Sample(strings.Repeat("é", 50)); got != strings.Repeat("é", 40) {
		t.Errorf("%q", got)
	}
}
