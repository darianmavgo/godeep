package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// The answers are those of Chromium 162 for the same pages.
func TestFrameSecurity(t *testing.T) {
	headers := map[string][][2]string{
		"/plain": nil,
		"/shut": {{"Cross-Origin-Opener-Policy", `same-origin; report-to="main"`}, {"Cross-Origin-Embedder-Policy", `require-corp; report-to="em"`},
			{"Cross-Origin-Opener-Policy-Report-Only", `same-origin-allow-popups; report-to="ro"`}, {"Cross-Origin-Embedder-Policy-Report-Only", `credentialless`},
			{"Content-Security-Policy", `img-src  'self' ; Default-Src *, script-src 'unsafe-inline' *`}, {"Content-Security-Policy-Report-Only", `font-src x.test; report-uri /r`},
			{"Permissions-Policy", `camera=(), usb=("https://a.test"), midi=(self), unload=*, nonsense=()`}},
		"/less": {{"Cross-Origin-Opener-Policy", `same-origin-allow-popups; report-to="main"`}, {"Cross-Origin-Embedder-Policy", `credentialless; report-to="em"`},
			{"Cross-Origin-Opener-Policy-Report-Only", `same-origin; report-to="ro"`}, {"Cross-Origin-Embedder-Policy-Report-Only", `require-corp`}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, h := range headers[r.URL.Path] {
			w.Header().Add(h[0], h[1])
		}
		w.Header().Set("Content-Type", "text/html")
		meta := ""
		if r.URL.Path == "/shut" {
			meta = `<meta http-equiv=Content-Security-Policy content="object-src  'none'">`
		}
		_, _ = w.Write([]byte(`<!doctype html><title>One</title>` + meta + `<p>x`))
	}))
	defer srv.Close()
	for path, want := range map[string]struct{ status, forbidden, frame string }{
		"/plain": {`{"status":{"coop":{"value":"UnsafeNone","reportOnlyValue":"UnsafeNone"},"coep":{"value":"None","reportOnlyValue":"None"}}}`, "unload",
			`"secureContextType":"SecureLocalhost","crossOriginIsolatedContextType":"NotIsolated","gatedAPIFeatures":[]`},
		"/shut": {`{"status":{"coop":{"value":"SameOriginPlusCoep","reportOnlyValue":"SameOriginAllowPopups","reportingEndpoint":"main","reportOnlyReportingEndpoint":"ro"},"coep":{"value":"RequireCorp","reportOnlyValue":"Credentialless","reportingEndpoint":"em"},"csp":[{"effectiveDirectives":"img-src  'self' ; Default-Src *","isEnforced":true,"source":"HTTP"},{"effectiveDirectives":"script-src 'unsafe-inline' *","isEnforced":true,"source":"HTTP"},{"effectiveDirectives":"font-src x.test; report-uri /r","isEnforced":false,"source":"HTTP"},{"effectiveDirectives":"object-src  'none'","isEnforced":true,"source":"Meta"}]}}`, "camera usb",
			`"secureContextType":"SecureLocalhost","crossOriginIsolatedContextType":"Isolated","gatedAPIFeatures":["SharedArrayBuffers","SharedArrayBuffersTransferAllowed"]`},
		"/less": {`{"status":{"coop":{"value":"SameOriginAllowPopups","reportOnlyValue":"SameOriginPlusCoep","reportingEndpoint":"main","reportOnlyReportingEndpoint":"ro"},"coep":{"value":"Credentialless","reportOnlyValue":"RequireCorp","reportingEndpoint":"em"}}}`, "unload", ""},
	} {
		c := connect(t, newTab(t, srv.URL+path))
		frame := `{"frameId":"` + c.s.FrameID() + `"}`
		got, _ := c.ask("Network.getSecurityIsolationStatus", frame)
		same := func(s string) (out string) { // the order of names doesn't count
			var v any
			if err := json.Unmarshal([]byte(s), &v); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(v)
			return string(b)
		}
		if same(got) != same(want.status) {
			t.Errorf("%s\n got %s\nwant %s", path, same(got), same(want.status))
		}
		var states struct {
			States []struct {
				Feature string
				Allowed bool
				Locator struct{ FrameID, BlockReason string }
			}
		}
		got, _ = c.ask("Page.getPermissionsPolicyState", frame)
		if err := json.Unmarshal([]byte(got), &states); err != nil {
			t.Fatal(err)
		}
		var forbidden []string
		for _, s := range states.States {
			if !s.Allowed {
				if forbidden = append(forbidden, s.Feature); s.Locator.FrameID != c.s.FrameID() || s.Locator.BlockReason != "Header" {
					t.Errorf("%s: %s is forbidden by %v", path, s.Feature, s.Locator)
				}
			}
		}
		slices.Sort(forbidden)
		if l := strings.Join(forbidden, " "); l != want.forbidden || len(states.States) != 81 {
			t.Errorf("%s: %d features, forbidden are %s", path, len(states.States), l)
		}
		if got, _ := c.ask("Page.getFrameTree", `{}`); !strings.Contains(got, want.frame) || !strings.Contains(got, `"securityOriginDetails":{"isLocalhost":true}`) {
			t.Errorf("%s: %s", path, got)
		}
		c.want("Page.getOriginTrials", frame, `{"originTrials":[]}`)
		c.want("Page.getOriginTrials", `{"frameId":"x"}`, `Invalid frame id`)
		c.want("Page.getPermissionsPolicyState", `{"frameId":"x"}`, `No frame for given id found in this target`)
		c.want("Network.getSecurityIsolationStatus", `{"frameId":"x"}`, `{"status":{}}`)
	}
}
