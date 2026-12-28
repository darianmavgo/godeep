package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The page asks for passkeys and says what came, with the length of what is random.
const passkeyPage = `<!doctype html><title>Passkeys</title><script>
const bytes = (n) => new Uint8Array(n).fill(7), of = (id) => [{ type: "public-key", id }];
let last;
function cbor(b, at) { // [value, where it ends]
	const kind = b[at] >> 5; let n = b[at++] & 31;
	if (n === 24) n = b[at++]; else if (n === 25) { n = b[at] << 8 | b[at + 1]; at += 2; }
	if (kind === 0) return [n, at];
	if (kind === 1) return [-1 - n, at];
	if (kind === 2) return ["bytes " + n, at + n];
	if (kind === 3) return [new TextDecoder().decode(b.subarray(at, at + n)), at + n];
	if (kind === 7) return [n === 21, at];
	const l = [];
	for (let i = 0; i < n * (kind === 5 ? 2 : 1); i++) { const [v, end] = cbor(b, at); at = end; l.push(v); }
	return [l, at];
}
const plain = (v) => v instanceof ArrayBuffer ? "bytes " + v.byteLength : v && typeof v === "object" ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, plain(v[k])])) : v;
function tell(c) {
	const r = c.response, d = new Uint8Array(r.getAuthenticatorData ? r.getAuthenticatorData() : r.authenticatorData);
	let at = 37;
	if (d[32] & 64) { at += 18 + (d[53] << 8 | d[54]); at = cbor(d, at)[1]; }
	const same = (o) => o.prf?.results && new Uint8Array(o.prf.results.first).join();
	const x = c.getClientExtensionResults(), prf = same(x);
	const out = { flags: d[32].toString(2), count: d[36], said: at < d.length ? cbor(d, at)[0] : "", results: plain(x), attachment: c.authenticatorAttachment,
		transports: r.getTransports ? r.getTransports() : "", user: r.userHandle ? r.userHandle.byteLength : "", prf: prf && last?.prf ? prf === last.prf : "" };
	if (r.getTransports) last = { id: c.rawId, prf };
	return JSON.stringify(out);
}
const wrong = (e) => e.name + ": " + e.message;
const make = (o) => navigator.credentials.create({ publicKey: { challenge: bytes(16), rp: { name: "x" }, user: { id: bytes(5), name: "ann", displayName: "Ann" },
	pubKeyCredParams: [{ type: "public-key", alg: -7 }], timeout: 1000, ...o } }).then(tell, wrong);
const ask = (o) => navigator.credentials.get({ publicKey: { challenge: bytes(16), timeout: 1000, ...o } }).then(tell, wrong);
</script>`

// TestWebAuthnSaid: what passkeys of the WebAuthn panel say to pages and to the tools,
// recorded from Chromium 162.
func TestWebAuthnSaid(t *testing.T) {
	address := strings.Replace(site(t, map[string]string{"/": passkeyPage}), "127.0.0.1", "localhost", 1) + "/"
	random := regexp.MustCompile(`"(credentialId|privateKey|authenticatorId)":"[^"]*"`)
	ask := func(c asker) string {
		var l []string
		note := func(got []string) {
			for _, m := range got {
				if _, after, ok := strings.Cut(m, `"method":"WebAuthn.`); ok {
					l = append(l, "   event "+random.ReplaceAllString(sorted(t, `{"method":"`+after), `"$1":"some"`))
				}
			}
		}
		page := func(script string) string {
			var got []string
			script = "var said = '', asked = (async () => " + script + ")().then((v) => { said = v; })"
			if o, ok := c.(*own); ok {
				if _, _, err := o.b.page.Runtime.EvalText(script, "test"); err != nil {
					t.Fatal(err)
				}
				for end := time.Now().Add(20 * time.Second); o.value("said") == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
					o.b.tick()
				}
				got = o.take()
			} else {
				got = append(c.run(script), c.do("Runtime.evaluate", `{"expression":"asked","awaitPromise":true}`)...)
			}
			answer := c.do("Runtime.evaluate", `{"expression":"said"}`)
			note(append(got, answer...))
			var v struct {
				Result struct{ Result struct{ Value string } }
			}
			if err := json.Unmarshal([]byte(answer[len(answer)-1]), &v); err != nil {
				t.Fatal(err)
			}
			return v.Result.Result.Value
		}
		const all = `"hasResidentKey":true,"hasUserVerification":true,"isUserVerified":true`
		for _, options := range []string{
			`"protocol":"u2f","transport":"usb"`,
			`"protocol":"ctap2","transport":"usb"`,
			`"protocol":"ctap2","transport":"internal","hasResidentKey":true`,
			`"protocol":"ctap2","ctap2Version":"ctap2_1","transport":"internal","hasCredBlob":true,"hasMinPinLength":true,` + all,
			`"protocol":"ctap2","ctap2Version":"ctap2_1","transport":"usb","hasCredBlob":true,"hasHmacSecret":true,"hasLargeBlob":true,` + all,
			`"protocol":"ctap2","ctap2Version":"ctap2_2","transport":"nfc","hasHmacSecretMc":true,"hasMinPinLength":true,"defaultBackupEligibility":true,"defaultBackupState":true,` + all,
			`"protocol":"ctap2","transport":"hybrid","hasPrf":true,` + all,
			`"protocol":"ctap2","ctap2Version":"ctap2_1","transport":"ble","hasCredBlob":true,"hasHmacSecret":true,"hasResidentKey":true`,
			`"protocol":"ctap2","transport":"usb","hasCmtgKey":true,` + all,
			`"protocol":"ctap2","transport":"cable","hasLargeBlob":true,"ctap2Version":"ctap2_1","automaticPresenceSimulation":true,` + all,
			`"protocol":"ctap2","transport":"smart-card","hasResidentKey":true,"hasUserVerification":true`,
		} {
			l = append(l, "", "== "+options)
			for _, two := range [][2]string{
				{`{}`, `{ allowCredentials: of(last.id) }`},
				{`{ authenticatorSelection: { residentKey: "required" } }`, `{}`},
				{`{ authenticatorSelection: { residentKey: "preferred", userVerification: "discouraged" }, extensions: { credProps: true } }`, `{ userVerification: "discouraged" }`},
				{`{ authenticatorSelection: { residentKey: "required", userVerification: "required" }, extensions: { credBlob: bytes(9), minPinLength: true, largeBlob: { support: "preferred" }, credentialProtectionPolicy: "userVerificationRequired", enforceCredentialProtectionPolicy: true } }`,
					`{ allowCredentials: of(last.id), extensions: { getCredBlob: true, largeBlob: { read: true } } }`},
				{`{ extensions: { credBlob: bytes(33), credentialProtectionPolicy: "userVerificationOptionalWithCredentialIDList" } }`, `{ allowCredentials: of(last.id), userVerification: "discouraged", extensions: { getCredBlob: true } }`},
				{`{ extensions: { credentialProtectionPolicy: "userVerificationOptional" } }`, ""},
				{`{ extensions: { enforceCredentialProtectionPolicy: true } }`, ""},
				{`{ extensions: { credentialProtectionPolicy: "userVerificationRequired" } }`, ""},
				{`{ extensions: { prf: {}, hmacCreateSecret: true } }`, `{ allowCredentials: of(last.id), extensions: { prf: { eval: { first: bytes(3) } } } }`},
				{`{ extensions: { prf: { eval: { first: bytes(3) } } } }`, `{ allowCredentials: of(last.id), extensions: { prf: { eval: { first: bytes(3), second: bytes(4) } } } }`},
				{`{ extensions: { prf: { eval: { first: bytes(3), second: bytes(4) } } } }`, `{ allowCredentials: of(last.id), userVerification: "discouraged", extensions: { prf: { eval: { first: bytes(3) } } } }`},
				{`{ extensions: { cmtgKeys: true } }`, `{ allowCredentials: of(last.id), extensions: { cmtgKeys: true } }`},
			} {
				note(c.do("WebAuthn.disable", ""))
				c.do("WebAuthn.enable", "")
				got := c.do("WebAuthn.addVirtualAuthenticator", `{"options":{`+options+`}}`)
				if !strings.Contains(got[len(got)-1], "authenticatorId") {
					l = append(l, got[len(got)-1][strings.Index(got[len(got)-1], ",")+1:])
					break
				}
				l = append(l, "make "+two[0])
				l = append(l, "   "+page("{ last = undefined; return make("+two[0]+") }"))
				if two[1] != "" && !strings.Contains(l[len(l)-1], "Error") {
					l = append(l, "ask "+two[1])
					l = append(l, "   "+page("ask("+two[1]+")"))
				}
			}
		}
		return strings.Join(l, "\n") + "\n"
	}
	file := filepath.Join("testdata", "webauthn.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, address))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// What follows each request, by the authenticator and the requests.
	parts := func(s string) (names []string, of map[string]string) {
		of = map[string]string{}
		var with, made, name string
		for l := range strings.Lines(strings.ReplaceAll(s, "\r\n", "\n")) {
			switch {
			case strings.HasPrefix(l, "== "):
				with, made, name = l, "", l
			case strings.HasPrefix(l, "make "):
				made, name = l, with+l
			case strings.HasPrefix(l, "ask "):
				name = with + made + l
			default:
				of[name] += l
				continue
			}
			names = append(names, name)
		}
		return names, of
	}
	_, got := parts(ask(newOwn(t, address)))
	names, said := parts(string(want))
	for _, name := range names {
		if got[name] != said[name] {
			t.Errorf("%s got\n%swant\n%s", name, got[name], said[name])
		}
	}
}

// sorted is JSON with its keys in order.
func sorted(t *testing.T, s string) string {
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(fmt.Errorf("%w: %s", err, s))
	}
	b, _ := json.Marshal(map[string]any{"method": v["method"], "params": v["params"]})
	return string(b)
}

// TestWebAuthnWarnings: what the console says about requests for passkeys, recorded from
// Chromium 162.
func TestWebAuthnWarnings(t *testing.T) {
	address := strings.Replace(site(t, map[string]string{"/": passkeyPage}), "127.0.0.1", "localhost", 1) + "/"
	random := regexp.MustCompile(`"(timestamp|scriptId)":("[^"]*"|[0-9.e+]+)`)
	ask := func(c asker) string {
		c.do("Log.enable", "")
		c.do("WebAuthn.enable", "")
		c.do("WebAuthn.addVirtualAuthenticator", `{"options":{"protocol":"ctap2","transport":"usb","hasResidentKey":true,"hasUserVerification":true,"isUserVerified":true}}`)
		var l []string
		for _, script := range []string{
			`make({})`,
			`(function outer() { make({}); })()`,
			`Promise.resolve().then(function later() { make({}); })`,
			`make({ pubKeyCredParams: [] })`,
			`make({ pubKeyCredParams: [{ type: "public-key", alg: -257 }, { type: "public-key", alg: -7 }] })`,
			`make({ pubKeyCredParams: [], attestation: "x", authenticatorSelection: { residentKey: "y", userVerification: "z", authenticatorAttachment: "w" } })`,
			`make({ user: { id: bytes(65), name: "ann", displayName: "Ann" } })`,
			`make({ rp: { name: "x", id: "example.com" } })`,
			`ask({ userVerification: "x" })`,
			`ask({ rpId: "example.com", userVerification: "" })`,
		} {
			l = append(l, script)
			got := c.do("Runtime.evaluate", fmt.Sprintf(`{"expression":%q}`, script+"; 1"))
			for range 10 {
				if o, ok := c.(*own); ok {
					o.settle(50 * time.Millisecond)
					got = append(got, o.take()...)
				} else {
					time.Sleep(50 * time.Millisecond)
				}
			}
			for _, m := range append(got, c.do("Runtime.evaluate", `{"expression":"1"}`)...) {
				if _, after, ok := strings.Cut(m, `"method":"Log.entryAdded"`); ok && !strings.Contains(m, "favicon") {
					l = append(l, "   "+strings.ReplaceAll(random.ReplaceAllString(sorted(t, `{"m":""`+after), `"$1":0`), address, "HOST/"))
				}
			}
		}
		return strings.Join(l, "\n") + "\n"
	}
	at := filepath.Join("testdata", "webauthnwarnings.txt")
	if exe := os.Getenv("DEVTOOLS_CHROMIUM"); exe != "" {
		if err := os.WriteFile(at, []byte(ask(newChromium(t, exe, address))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	if got := ask(newOwn(t, address)); got != string(want) {
		a, b := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := range max(len(a), len(b)) {
			if i >= len(a) || i >= len(b) || a[i] != b[i] {
				t.Errorf("line %d\n%s\nwant\n%s", i+1, strings.Join(a[min(i, len(a)):min(i+1, len(a))], ""), strings.Join(b[min(i, len(b)):min(i+1, len(b))], ""))
			}
		}
	}
}
