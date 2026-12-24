package fetch

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestVerifySRI(t *testing.T) {
	body := []byte(`console.log("hello sri");`)
	h256 := sha256.Sum256(body)
	h384 := sha512.Sum384(body)
	s256 := "sha256-" + base64.StdEncoding.EncodeToString(h256[:])
	s384 := "sha384-" + base64.StdEncoding.EncodeToString(h384[:])

	if err := VerifySRI(s256, body); err != nil {
		t.Fatalf("valid sha256 failed: %v", err)
	}
	if err := VerifySRI(s256+" "+s384, body); err != nil {
		t.Fatalf("valid multi-hash failed: %v", err)
	}
	if err := VerifySRI("sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", body); err == nil {
		t.Fatalf("expected mismatch error for bad sha256")
	}
	// Strongest algorithm (sha384) must match even if weaker sha256 matches.
	if err := VerifySRI(s256+" sha384-bad", body); err == nil {
		t.Fatalf("expected strongest-alg sha384 mismatch to fail")
	}
}

func TestCSPPolicyAllows(t *testing.T) {
	csp := ParseCSP("default-src 'self'; script-src 'self' https://*.githubassets.com 'nonce-abc123'; img-src * data:; upgrade-insecure-requests")
	if csp == nil || !csp.UpgradeInsecureRequests {
		t.Fatalf("expected parsed CSP with upgrade-insecure-requests")
	}
	if !csp.Allows("script-src", "https://github.com", "https://github.githubassets.com/app.js", "") {
		t.Fatalf("wildcard subdomain script should be allowed")
	}
	if csp.Allows("script-src", "https://github.com", "https://evil.example/x.js", "") {
		t.Fatalf("unlisted script host should be blocked")
	}
	if !csp.Allows("script-src", "https://github.com", "https://evil.example/x.js", "abc123") {
		t.Fatalf("matching nonce should be allowed")
	}
	if !csp.Allows("img-src", "https://github.com", "data:image/png;base64,AA==", "") {
		t.Fatalf("data: image should be allowed")
	}
	if csp.Allows("connect-src", "https://github.com", "https://api.other.test/v1", "") {
		t.Fatalf("connect-src falls back to default-src 'self' and should block other origin")
	}
}

func TestHSTSStoreUpgradeAndExpiry(t *testing.T) {
	st := NewHSTSStore()
	now := time.Unix(1_700_000_000, 0)
	uHTTPS, _ := url.Parse("https://example.com/")
	st.Observe(uHTTPS, "max-age=3600; includeSubDomains", now)

	uHTTP, _ := url.Parse("http://sub.example.com/path")
	up, changed := st.Upgrade(uHTTP, now.Add(10*time.Minute))
	if !changed || up.Scheme != "https" {
		t.Fatalf("expected HSTS upgrade for subdomain, got changed=%v url=%s", changed, up)
	}
	if _, changed := st.Upgrade(uHTTP, now.Add(2*time.Hour)); changed {
		t.Fatalf("expired HSTS should not upgrade")
	}
	// max-age=0 deletes policy
	st.Observe(uHTTPS, "max-age=0", now)
	if _, changed := st.Upgrade(uHTTP, now); changed {
		t.Fatalf("deleted HSTS should not upgrade")
	}
}

func TestCORSPreflightAndResponseCheck(t *testing.T) {
	simple := http.Header{"Content-Type": {"text/plain;charset=UTF-8"}}
	if NeedsCORSPreflight("POST", simple) {
		t.Fatalf("simple POST text/plain should not need preflight")
	}
	jsonHdr := http.Header{"Content-Type": {"application/json"}}
	if !NeedsCORSPreflight("POST", jsonHdr) {
		t.Fatalf("POST application/json must need preflight")
	}
	if !NeedsCORSPreflight("DELETE", nil) {
		t.Fatalf("DELETE must need preflight")
	}

	rh := http.Header{"Access-Control-Allow-Origin": {"*"}}
	if err := CheckCORSResponse("https://app.test", false, rh); err != nil {
		t.Fatalf("wildcard without creds should pass: %v", err)
	}
	if err := CheckCORSResponse("https://app.test", true, rh); err == nil {
		t.Fatalf("wildcard with creds must fail")
	}
	rhCred := http.Header{
		"Access-Control-Allow-Origin":      {"https://app.test"},
		"Access-Control-Allow-Credentials": {"true"},
	}
	if err := CheckCORSResponse("https://app.test", true, rhCred); err != nil {
		t.Fatalf("exact origin + credentials should pass: %v", err)
	}
}

func TestCheckMixedContent(t *testing.T) {
	page, _ := url.Parse("https://secure.example/app")
	httpScript, _ := url.Parse("http://cdn.example/a.js")
	localScript, _ := url.Parse("http://127.0.0.1:8080/a.js")
	httpImg, _ := url.Parse("http://cdn.example/a.png")

	if err := CheckMixedContent(page, httpScript, "script"); err == nil {
		t.Fatalf("active http script on https page must be blocked")
	}
	if err := CheckMixedContent(page, localScript, "script"); err != nil {
		t.Fatalf("loopback http script should be allowed: %v", err)
	}
	if err := CheckMixedContent(page, httpImg, "image"); err != nil {
		t.Fatalf("passive http image should not be blocked: %v", err)
	}
}

func TestUpgrades(t *testing.T) {
	for in, want := range map[string]string{"http://a.com/x": "https://a.com/x", "http://a.com:80/": "https://a.com/", "http://a.com:8080/": "https://a.com:8080/",
		"ws://a.com/": "wss://a.com/", "http://localhost/": "http://localhost/", "data:x": "data:x"} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := Upgraded(u).String(); got != want {
			t.Errorf("%s goes to %s, want %s", in, got, want)
		}
	}
	if !AsksUpgrades("default-src *", "img-src *, upgrade-insecure-requests; font-src *") || AsksUpgrades("default-src upgrade-insecure-requests") {
		t.Error("the policy is misread")
	}
}
