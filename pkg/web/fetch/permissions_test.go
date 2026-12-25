package fetch

import (
	"strings"
	"testing"
)

// TestPolicyNotices has what Chromium 162 says of these headers.
func TestPolicyNotices(t *testing.T) {
	for _, c := range []struct{ feature, permissions, want string }{
		{"camera 'none'; microphone 'none'; what 'self'", `interest-cohort=(), camera=(self), foo-bar=*, unload=(), microphone=(nope), midi=("https://a.test" 3)`,
			`Error with Feature-Policy header: Unrecognized feature: 'what'.
Error with Feature-Policy header: Some features are specified in both Feature-Policy and Permissions-Policy header: camera, microphone. Values defined in Permissions-Policy header will be used.
Error with Permissions-Policy header: Invalid allowlist item(nope) for feature microphone. Allowlist item must be *, self or quoted url.
Error with Permissions-Policy header: Invalid allowlist item for feature midi. Allowlist item must be *, self, or quoted url.
Error with Permissions-Policy header: Unrecognized feature: 'interest-cohort'.
Error with Permissions-Policy header: Unrecognized feature: 'foo-bar'.`},
		{"", `camera=(), microphone=(self "https://b.test");report-to=x, ch-ua=*`, ""},
		{"", "camera 'none'", "Error with Permissions-Policy header: Parse of permissions policy failed because of errors reported by structured header parser."},
		{"", "", ""},
	} {
		var l []string
		for _, n := range PolicyNotices([]string{c.feature}, []string{c.permissions}, false) {
			l = append(l, n.Text)
		}
		if got := strings.Join(l, "\n"); got != c.want {
			t.Errorf("%s | %s:\n%s\nnot\n%s", c.feature, c.permissions, got, c.want)
		}
	}
}
