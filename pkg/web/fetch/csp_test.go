package fetch

import (
	"net/url"
	"testing"
)

func TestCSPAddresses(t *testing.T) {
	self, _ := url.Parse("https://app.test/x/page")
	for _, c := range []struct {
		policy, directive, address string
		ok                         bool
	}{
		{"default-src 'self'", "img-src", "https://app.test/a.png", true},
		{"default-src 'self'", "img-src", "https://app.test:444/a.png", false},
		{"default-src 'self'", "img-src", "https://cdn.test/a.png", false},
		{"default-src 'self'", "connect-src", "wss://app.test/live", true},
		{"default-src 'self'", "form-action", "https://cdn.test/", true},
		{"default-src 'self'", "base-uri", "https://cdn.test/", true},
		{"form-action 'none'", "form-action", "https://app.test/", false},
		{"img-src *", "img-src", "https://any.test/", true},
		{"img-src *", "img-src", "data:image/png,", false},
		{"img-src * data:", "img-src", "data:image/png,", true},
		{"img-src *", "script-src-elem", "https://any.test/", true},
		{"script-src", "script-src-elem", "https://app.test/", false},
		{"script-src 'none'", "script-src-elem", "https://app.test/", false},
		{"script-src-elem 'none'; script-src *", "script-src-elem", "https://app.test/", false},
		{"img-src *.cdn.test", "img-src", "https://a.b.cdn.test/", true},
		{"img-src *.cdn.test", "img-src", "https://cdn.test/", false},
		{"img-src *.cdn.test", "img-src", "https://evilcdn.test/", false},
		{"img-src cdn.test", "img-src", "http://cdn.test/", false},
		{"img-src http://cdn.test", "img-src", "https://cdn.test/", true},
		{"img-src https://cdn.test", "img-src", "http://cdn.test/", false},
		{"img-src https://cdn.test:8443", "img-src", "https://cdn.test:8443/", true},
		{"img-src https://cdn.test", "img-src", "https://cdn.test:8443/", false},
		{"img-src https://cdn.test:*", "img-src", "https://cdn.test:8443/", true},
		{"img-src https://cdn.test/a/", "img-src", "https://cdn.test/a/b.png", true},
		{"img-src https://cdn.test/a", "img-src", "https://cdn.test/a/b.png", false},
		{"img-src https:", "img-src", "https://any.test/", true},
		{"img-src https:", "img-src", "http://any.test/", false},
		{"IMG-SRC HTTPS://CDN.TEST", "img-src", "https://cdn.test/", true},
		{"img-src a.test; img-src b.test", "img-src", "https://b.test/", false},
		{"img-src *, img-src 'self'", "img-src", "https://b.test/", false},
		{"child-src a.test; default-src *", "frame-src", "https://b.test/", false},
		{"script-src https: 'strict-dynamic'", "script-src-elem", "https://b.test/", false},
	} {
		u, _ := url.Parse(c.address)
		if v, _ := ParseCSP(c.policy, self).Allow(CSPUse{Directive: c.directive, URL: u}); (v == nil) != c.ok {
			t.Errorf("%q, %s %s: %v, want allowed %v", c.policy, c.directive, c.address, v, c.ok)
		}
	}
	u, _ := url.Parse("https://cdn.test/b/x.js")
	for _, c := range []struct {
		policy string
		use    CSPUse
		ok     bool
	}{
		{"script-src https://cdn.test/a/", CSPUse{Redirected: true}, true},
		{"script-src 'nonce-Ab1'", CSPUse{Nonce: "Ab1"}, true},
		{"script-src 'nonce-Ab1'", CSPUse{Nonce: "ab1"}, false},
		{"script-src 'nonce-Ab1'", CSPUse{}, false},
		{"script-src 'nonce-Ab1' 'strict-dynamic'", CSPUse{Dynamic: true}, true},
		{"script-src 'sha256-abc='", CSPUse{Integrity: "sha256-abc="}, true},
		{"script-src 'sha256-abc='", CSPUse{Integrity: "sha256-abc= sha256-other"}, false},
	} {
		c.use.Directive, c.use.URL = "script-src-elem", u
		if v, _ := ParseCSP(c.policy, self).Allow(c.use); (v == nil) != c.ok {
			t.Errorf("%q, %+v: %v, want allowed %v", c.policy, c.use, v, c.ok)
		}
	}
}

func TestCSPInline(t *testing.T) {
	const hash = "'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='" // of alert('Hello, world.');
	const text = "alert('Hello, world.');"
	for _, c := range []struct {
		policy, directive, nonce string
		ok                       bool
	}{
		{"img-src 'none'", "script-src-elem", "", true},
		{"default-src *", "script-src-elem", "", false},
		{"default-src 'unsafe-inline'", "script-src-elem", "", true},
		{"script-src 'unsafe-inline' 'nonce-a'", "script-src-elem", "", false},
		{"script-src 'unsafe-inline' 'nonce-a'", "script-src-elem", "a", true},
		{"script-src 'nonce-a'", "script-src-attr", "a", false},
		{"script-src " + hash, "script-src-elem", "", true},
		{"script-src " + hash, "script-src-attr", "", false},
		{"script-src 'unsafe-hashes' " + hash, "script-src-attr", "", true},
		{"style-src 'self'", "style-src-elem", "", false},
		{"style-src 'self'", "script-src-elem", "", true},
	} {
		if v, _ := ParseCSP(c.policy, nil).AllowInline(c.directive, c.nonce, text, false); (v == nil) != c.ok {
			t.Errorf("%q, %s: %v, want allowed %v", c.policy, c.directive, v, c.ok)
		}
	}
	for _, c := range []struct {
		policy, directive string
		ok                bool
	}{
		{"script-src 'nonce-a' 'strict-dynamic'", "script-src-elem", true},
		{"script-src 'nonce-a' 'strict-dynamic'", "script-src-attr", false},
		{"script-src 'nonce-a'", "script-src-elem", false},
	} {
		if v, _ := ParseCSP(c.policy, nil).AllowInline(c.directive, "", text, true); (v == nil) != c.ok {
			t.Errorf("made by a script, %q, %s: %v, want allowed %v", c.policy, c.directive, v, c.ok)
		}
	}
	if v, _ := ParseCSP("script-src 'self'", nil).AllowEval(); v == nil {
		t.Error("eval is allowed")
	}
	if v, _ := ParseCSP("style-src 'self'", nil).AllowEval(); v != nil {
		t.Error(v)
	}
}
