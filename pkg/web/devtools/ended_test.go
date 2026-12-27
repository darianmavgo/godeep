package devtools

import (
	"encoding/json"
	"testing"
)

// A session that ends after the page has, while another one keeps call chains.
func TestLeaveEndedPage(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<script>1</script>"})+"/")
	one, two := &probe{t: t, b: b}, &probe{t: t, b: b}
	for _, p := range []*probe{one, two} {
		p.s = NewSession(b, func(m []byte) {
			var x map[string]any
			_ = json.Unmarshal(m, &x)
			p.got = append(p.got, x)
		})
		p.call("Debugger.enable", "")
		p.call("Debugger.setAsyncCallStackDepth", `{"maxDepth":4}`)
	}
	_ = b.page.Close()
	one.s.Close()
	two.s.Close()
}
