package devtools

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// wait evaluates js, a promise, in c's page.
func (c *talker) wait(b interface{ tick() }, js string) string {
	c.eval(`var got = "waits"; Promise.resolve(` + js + `).then((v) => { got = typeof v === "string" ? v : JSON.stringify(v); }, (e) => { got = e.name + ": " + e.message; }); ""`)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if b.tick(); c.eval("got") != "waits" {
			break
		}
	}
	return c.eval("got")
}

func TestWebAuthn(t *testing.T) {
	at := strings.Replace(site(t, map[string]string{"/": `<!doctype html><title>One</title><script>
const id = new Uint8Array([1, 2, 3]), challenge = new Uint8Array([9, 9]);
const make = (o) => navigator.credentials.create({ publicKey: { challenge, rp: { name: "x" }, user: { id, name: "ann", displayName: "Ann" }, pubKeyCredParams: [{ type: "public-key", alg: -7 }], ...o } });
const ask = (o) => navigator.credentials.get({ publicKey: { challenge, ...o } });
</script>`}), "127.0.0.1", "localhost", 1)
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	const none = "NotAllowedError: The operation either timed out"
	if got := c.ask("WebAuthn.addVirtualAuthenticator", `{"options":{"protocol":"ctap2","transport":"usb"}}`); !strings.Contains(got, "has not been enabled") {
		t.Error(got)
	}
	if got := c.wait(b, "make({})"); !strings.HasPrefix(got, none) {
		t.Errorf("without authenticators: %s", got)
	}
	c.ask("WebAuthn.enable", "{}")
	for options, want := range map[string]string{
		`"protocol":"ctap3","transport":"usb"`:                     "The protocol is not valid",
		`"protocol":"ctap2","transport":"x"`:                       "The transport is not valid",
		`"protocol":"u2f","transport":"internal"`:                  "U2F only supports",
		`"protocol":"ctap2","transport":"usb","hasLargeBlob":true`: "resident key support",
		`"protocol":"ctap2","transport":"usb","hasCredBlob":true`:  "CTAP 2.1",
	} {
		if got := c.ask("WebAuthn.addVirtualAuthenticator", `{"options":{`+options+`}}`); !strings.Contains(got, want) {
			t.Errorf("%s: %s", options, got)
		}
	}
	if got := c.wait(b, "make({ timeout: 100 })"); !strings.HasPrefix(got, none) {
		t.Errorf("nobody answers: %s", got)
	}
	add := func(options string) string {
		t.Helper()
		var r struct{ AuthenticatorID string }
		if got := c.ask("WebAuthn.addVirtualAuthenticator", `{"options":{`+options+`}}`); json.Unmarshal([]byte(got), &r) != nil || r.AuthenticatorID == "" {
			t.Fatal(got)
		}
		return `"authenticatorId":"` + r.AuthenticatorID + `"`
	}

	type made struct {
		ID, Type, AuthenticatorAttachment string
		ClientExtensionResults            map[string]json.RawMessage
		Response                          struct {
			ClientDataJSON, AuthenticatorData, AttestationObject, PublicKey, Signature, UserHandle string
			PublicKeyAlgorithm                                                                     int
			Transports                                                                             []string
		}
	}
	bytesOf := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	read := func(js string) (m made) {
		t.Helper()
		if got := c.wait(b, js); json.Unmarshal([]byte(got), &m) != nil {
			t.Fatalf("%s: %s", js, got)
		}
		return m
	}
	check := func(key []byte, m made) {
		t.Helper()
		pub, err := x509.ParsePKIXPublicKey(key)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(bytesOf(m.Response.ClientDataJSON))
		signed, sig := append(bytesOf(m.Response.AuthenticatorData), hash[:]...), bytesOf(m.Response.Signature)
		sum := sha256.Sum256(signed)
		ok := false
		switch k := pub.(type) {
		case *ecdsa.PublicKey:
			ok = ecdsa.VerifyASN1(k, sum[:], sig)
		case ed25519.PublicKey:
			ok = ed25519.Verify(k, signed, sig)
		case *rsa.PublicKey:
			ok = rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], sig) == nil
		case *mldsa.PublicKey:
			ok = mldsa.Verify(k, signed, sig, nil) == nil
		}
		if !ok {
			t.Errorf("the signature of a %T is wrong", pub)
		}
	}

	a := add(`"protocol":"ctap2","ctap2Version":"ctap2_1","transport":"internal","hasResidentKey":true,"hasUserVerification":true,"hasLargeBlob":true,"hasPrf":true,"isUserVerified":true`)
	if got := c.wait(b, "PublicKeyCredential.isUserVerifyingPlatformAuthenticatorAvailable()"); got != "true" {
		t.Error("no platform authenticator")
	}
	c.events = nil
	m := read(`make({ attestation: "direct", authenticatorSelection: { residentKey: "required" }, extensions: { credProps: true, prf: { eval: { first: id } }, largeBlob: { support: "required" } } })`)
	r := m.Response
	if data := string(bytesOf(r.ClientDataJSON)); !strings.HasPrefix(data, `{"type":"webauthn.create","challenge":"CQk","origin":"`+at+`","crossOrigin":false`) {
		t.Error(data)
	}
	auth := bytesOf(r.AuthenticatorData)
	if rp := sha256.Sum256([]byte("localhost")); string(auth[:32]) != string(rp[:]) || auth[32] != 0x45 || auth[36] != 1 || !strings.Contains(string(bytesOf(r.AttestationObject)), "packed") {
		t.Errorf("authenticator data %x", auth)
	}
	if m.Type != "public-key" || m.AuthenticatorAttachment != "platform" || r.PublicKeyAlgorithm != -7 || !slices.Equal(r.Transports, []string{"internal"}) || len(m.ClientExtensionResults) != 3 {
		t.Errorf("%+v", m)
	}
	if len(c.events) != 1 || !strings.Contains(c.events[0], "WebAuthn.credentialAdded") || !strings.Contains(c.events[0], `"userName":"ann"`) {
		t.Errorf("events %s", c.events)
	}
	got := read(`ask({})`)
	if check(bytesOf(r.PublicKey), got); got.ID != m.ID || got.Response.UserHandle != "AQID" {
		t.Errorf("%+v", got)
	}
	if got := c.wait(b, `make({ excludeCredentials: [{ type: "public-key", id: Uint8Array.fromBase64("`+m.ID+`", { alphabet: "base64url" }) }] })`); !strings.HasPrefix(got, "InvalidStateError") {
		t.Error(got)
	}
	one := `allowCredentials: [{ type: "public-key", id: Uint8Array.fromBase64("` + m.ID + `", { alphabet: "base64url" }) }]`
	read(`ask({ ` + one + `, extensions: { largeBlob: { write: id } } })`)
	if got := read(`ask({ ` + one + `, extensions: { largeBlob: { read: true }, prf: { eval: { first: id } } } })`); string(got.ClientExtensionResults["largeBlob"]) != `{"blob":"AQID"}` ||
		!strings.Contains(string(m.ClientExtensionResults["prf"]), strings.Trim(string(got.ClientExtensionResults["prf"]), "{}")) {
		t.Errorf("extensions %s, at first %s", got.ClientExtensionResults, m.ClientExtensionResults)
	}
	if got := c.ask("WebAuthn.getCredentials", "{"+a+"}"); !strings.Contains(got, `"signCount":4`) || !strings.Contains(got, `"largeBlob":"AQID"`) {
		t.Error(got)
	}

	// A credential goes from one to another.
	var l struct{ Credentials []json.RawMessage }
	if err := json.Unmarshal([]byte(c.ask("WebAuthn.getCredentials", "{"+a+"}")), &l); err != nil || len(l.Credentials) != 1 {
		t.Fatal(err, l)
	}
	c.events = nil
	c.ask("WebAuthn.clearCredentials", "{"+a+"}")
	if got := c.wait(b, "ask({})"); !strings.HasPrefix(got, none) || len(c.events) != 1 || !strings.Contains(c.events[0], "credentialDeleted") {
		t.Errorf("after clearing: %s, %s", got, c.events)
	}
	if got := c.ask("WebAuthn.addCredential", "{"+a+`,"credential":`+string(l.Credentials[0])+"}"); got != "{}" {
		t.Error(got)
	}
	check(bytesOf(r.PublicKey), read("ask({})"))
	c.wait(b, `PublicKeyCredential.signalCurrentUserDetails({ rpId: "localhost", userId: "AQID", name: "eve", displayName: "Eve" })`)
	if got := c.ask("WebAuthn.getCredentials", "{"+a+"}"); !strings.Contains(got, `"userName":"eve"`) {
		t.Error(got)
	}
	c.wait(b, `PublicKeyCredential.signalUnknownCredential({ rpId: "localhost", credentialId: "`+m.ID+`" })`)
	if got := c.ask("WebAuthn.getCredentials", "{"+a+"}"); got != `{"credentials":[]}` {
		t.Error(got)
	}

	for _, alg := range []string{"-8", "-35", "-257", "-48"} {
		m := read(`make({ pubKeyCredParams: [{ type: "public-key", alg: ` + alg + ` }] })`)
		got := read(`ask({ allowCredentials: [{ type: "public-key", id: Uint8Array.fromBase64("` + m.ID + `", { alphabet: "base64url" }) }] })`)
		if got.Response.UserHandle != "" {
			t.Error("a user handle of a key that isn't resident")
		}
		if alg != "-35" { // SHA-384
			check(bytesOf(m.Response.PublicKey), got)
		}
	}
	c.ask("WebAuthn.setUserVerified", "{"+a+`,"isUserVerified":false}`)
	if got := c.wait(b, "make({})"); !strings.HasPrefix(got, none) {
		t.Errorf("not verified: %s", got)
	}
	c.ask("WebAuthn.removeVirtualAuthenticator", "{"+a+"}")

	// One that comes while the page waits, of the oldest kind.
	c.eval(`var late = "waits"; make({ attestation: "direct" }).then((k) => { late = k.authenticatorAttachment + " " + new TextDecoder().decode(k.response.attestationObject).includes("fido-u2f"); }, (e) => { late = e.name; }); ""`)
	b.tick()
	if got := c.wait(b, "make({})"); got != "OperationError: A request is already pending." {
		t.Error(got)
	}
	add(`"protocol":"u2f","transport":"usb"`)
	for end := time.Now().Add(5 * time.Second); c.eval("late") == "waits" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		b.tick()
	}
	if got := c.eval("late"); got != "cross-platform true" {
		t.Error(got)
	}
	c.ask("WebAuthn.disable", "{}")
	if got := c.wait(b, "ask({})"); !strings.HasPrefix(got, none) {
		t.Error(got)
	}
}

// TestWebAuthnChoice: with enableUI, as the panel has it, a security key answers before
// the device itself, whichever came first.
func TestWebAuthnChoice(t *testing.T) {
	b := newTab(t, strings.Replace(site(t, map[string]string{"/": "<p>One<script>1</script>"}), "127.0.0.1", "localhost", 1)+"/")
	c := newTalker(t, b)
	for enable, want := range map[string]string{`{"enableUI":true}`: "cross-platform", "{}": "platform"} {
		c.ask("WebAuthn.enable", enable)
		c.ask("WebAuthn.addVirtualAuthenticator", `{"options":{"protocol":"ctap2","transport":"internal","hasUserVerification":true,"isUserVerified":true}}`)
		c.ask("WebAuthn.addVirtualAuthenticator", `{"options":{"protocol":"ctap2","transport":"nfc"}}`)
		if got := c.wait(b, `navigator.credentials.create({ publicKey: { challenge: new Uint8Array(9), rp: { name: "x" }, user: { id: new Uint8Array(1), name: "ann", displayName: "Ann" },
			pubKeyCredParams: [{ type: "public-key", alg: -7 }] } }).then((c) => c.authenticatorAttachment)`); got != want {
			t.Errorf("%s: %s", enable, got)
		}
		c.ask("WebAuthn.disable", "{}")
	}
}
