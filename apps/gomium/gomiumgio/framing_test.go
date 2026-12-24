package gomiumgio

import (
	"testing"
	"time"
)

// Who may show a page in a frame: X-Frame-Options, and frame-ancestors of every
// policy, which goes before it.
func TestSecurityFraming(t *testing.T) {
	s := newWebSite(t)
	for _, c := range []struct {
		name, at, around string
		headers          []string
		shown            bool
	}{
		{"nothing said", "bank.test", "app.test", nil, true},
		{"deny", "bank.test", "app.test", []string{"X-Frame-Options", "DENY"}, false},
		{"sameorigin, own", "app.test", "app.test", []string{"X-Frame-Options", "SAMEORIGIN"}, true},
		{"sameorigin, another", "bank.test", "app.test", []string{"X-Frame-Options", "SAMEORIGIN"}, false},
		{"twice sameorigin", "app.test", "app.test", []string{"X-Frame-Options", "SAMEORIGIN, SAMEORIGIN"}, true},
		{"none", "app.test", "app.test", []string{"Content-Security-Policy", "frame-ancestors 'none'"}, false},
		{"listed", "bank.test", "app.test", []string{"Content-Security-Policy", "frame-ancestors https://app.test", "X-Frame-Options", "DENY"}, true},
		{"not listed", "bank.test", "app.test", []string{"Content-Security-Policy", "frame-ancestors https://shop.test"}, false},
		{"all policies count", "bank.test", "app.test", []string{"Content-Security-Policy", "frame-ancestors *", "Content-Security-Policy", "frame-ancestors 'self'"}, false},
		{"only reported", "bank.test", "app.test", []string{"Content-Security-Policy-Report-Only", "frame-ancestors 'none'"}, true},
		{"all around count", "app.test", "evil.test", []string{"X-Frame-Options", "SAMEORIGIN"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.page(c.at+"/inside", `<script>top.postMessage("shown", "*")</script>`, c.headers...)
			inner := `<iframe src="https://` + c.at + `/inside"></iframe>`
			s.page("app.test/middle", inner)
			if c.around != "app.test" { // through a page of its own
				inner = `<iframe src="https://app.test/middle"></iframe>`
			}
			s.page(c.around+"/", `<!doctype html><title>waiting</title><script>onmessage = (e) => document.title = e.data</script>`+inner)
			b := s.open(t, s.profile(), "https://"+c.around+"/")
			defer b.quit()
			b.title("waiting")
			if got := b.wait(time.Second, func() bool { return b.win.tab().title() == "shown" }); got != c.shown {
				t.Errorf("shown %v, want %v", got, c.shown)
			}
		})
	}
}
