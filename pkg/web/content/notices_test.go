package content

import (
	"net/http"
	"strings"
	"testing"
)

// TestNotices has what Chromium 162's console says of headers, links and frames
// that it can do nothing with, and of what scripts may no longer do.
func TestNotices(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<!DOCTYPE html>
<meta name="apple-mobile-web-app-capable" content="yes">
<link rel=preload as=script href=""><link rel=preload href="data:,x"><link rel=preload as=video href="data:,x">
<iframe sandbox="allow-scripts allow-same-origin" srcdoc=x></iframe>
<iframe sandbox="allow-scripts" srcdoc=x></iframe>
<iframe allow="nonsense; fullscreen" allowfullscreen></iframe>
<script>
document.domain = "a.test";
performance.getEntriesByType("longtask"); performance.getEntriesByType("paint");
var rights = [document.featurePolicy.features().length, document.featurePolicy.allowsFeature("camera"), document.featurePolicy.allowsFeature("usb"), document.featurePolicy.allowsFeature("unload")].join();
</script>`, Options{Header: http.Header{"Permissions-Policy": {"interest-cohort=(), camera=()"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if v, err := p.EvalV8(t.Context(), "rights"); err != nil || v != "79,false,true,false" {
		t.Errorf("featurePolicy: %v %v", v, err)
	}
	var l []string
	for _, c := range p.Console {
		l = append(l, c.Text)
	}
	got := strings.Join(l, "\n")
	for _, want := range []string{
		"Error with Permissions-Policy header: Unrecognized feature: 'interest-cohort'.",
		"<link rel=preload> has an invalid `href` value",
		"<link rel=preload> must have a valid `as` value",
		"<link rel=preload> uses an unsupported `as` value",
		"An iframe which has both allow-scripts and allow-same-origin for its sandbox attribute can escape its sandboxing.",
		"Unrecognized feature: 'nonsense'.",
		"Allow attribute will take precedence over 'allowfullscreen'.",
		"document.domain mutation is ignored because the surrounding agent cluster is origin-keyed.",
		"Deprecated API for given entry type.",
		`<meta name="apple-mobile-web-app-capable" content="yes"> is deprecated. Please include <meta name="mobile-web-app-capable" content="yes">`,
	} {
		if n := strings.Count(got, want); n != 1 {
			t.Errorf("%d times %q in\n%s", n, want, got)
		}
	}
}
