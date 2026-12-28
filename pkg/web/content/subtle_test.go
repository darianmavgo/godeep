package content

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// What scripts do in a page at u, and return in the end.
func runAt(t *testing.T, u, body string) string { return runWith(t, fetch.New(), u, body) }

func runWith(t *testing.T, f *fetch.Fetcher, u, body string) string {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), u, `<body><pre id=o></pre><script>(async () => {`+body+`})().catch(e => "FAILED " + e + e.stack).then(t => { o.textContent = t; document.title = "done"; })</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true, Fetcher: f})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		p.Tick() // its timers, if loading it didn't last until the end
		if v, err := p.EvalConsole(`document.title === "done"`); err == nil && v == "true" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the script doesn't end")
		}
	}
	v, err := p.EvalV8(t.Context(), `o.textContent`)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(v)
}

func runInPage(t *testing.T, body string) string { return runAt(t, "https://key.test/", body) }

// testdata/subtle.txt is what Chrome 159 answered to testdata/subtle.js.
func TestSubtleCryptoLikeChrome(t *testing.T) {
	js, err := os.ReadFile("testdata/subtle.js")
	if err != nil {
		t.Fatal(err)
	}
	txt, err := os.ReadFile("testdata/subtle.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := func(b string) []string {
		return strings.Split(strings.TrimSpace(strings.ReplaceAll(b, "\r\n", "\n")), "\n")
	}
	got, want := lines(runInPage(t, string(js))), lines(string(txt))
	if len(got) != len(want) {
		t.Errorf("%d answers, want %d", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("got  %s\nwant %s", got[i], want[i])
		}
	}
}

// Published test vectors: NIST SP 800-38A and the GCM paper, RFC 3394, 4231,
// 5869, 6070 and 7748.
func TestSubtleCryptoVectors(t *testing.T) {
	got := runInPage(t, `
const S = crypto.subtle, un = (s) => Uint8Array.from(s.match(/../g) || [], (h) => parseInt(h, 16)), hex = (x) => Array.from(new Uint8Array(x), (c) => c.toString(16).padStart(2, "0")).join(""), s8 = (s) => new TextEncoder().encode(s);
const raw = (k, a, u, x = true) => S.importKey("raw", typeof k === "string" ? un(k) : k, a, x, u), out = [];
const is = async (name, p, want) => { const h = hex(await p); if (h !== want) out.push(name + ": " + h + ", want " + want); };
const nist = "2b7e151628aed2a6abf7158809cf4f3c", block = un("6bc1bee22e409f96e93d7e117393172a");
await is("CBC", S.encrypt({ name: "AES-CBC", iv: un("000102030405060708090a0b0c0d0e0f") }, await raw(nist, "AES-CBC", ["encrypt"]), block).then((b) => b.slice(0, 16)), "7649abac8119b246cee98e9b12e9197d");
await is("CTR", S.encrypt({ name: "AES-CTR", counter: un("f0f1f2f3f4f5f6f7f8f9fafbfcfdfeff"), length: 128 }, await raw(nist, "AES-CTR", ["encrypt"]), block), "874d6191b620e3261bef6864990db6ce");
await is("GCM", S.encrypt({ name: "AES-GCM", iv: new Uint8Array(12) }, await raw(new Uint8Array(16), "AES-GCM", ["encrypt"]), new Uint8Array(16)), "0388dace60b6a392f328c2b971b2fe78ab6e47d42cec13bdf53a67b21257bddf");
await is("KW", S.wrapKey("raw", await raw("00112233445566778899aabbccddeeff", "AES-CBC", ["encrypt"]), await raw("000102030405060708090a0b0c0d0e0f", "AES-KW", ["wrapKey"]), "AES-KW"), "1fa68b0a8112b447aef34bd8fb5a7b829d3e862371d2cfe5");
await is("HMAC", S.sign("HMAC", await raw(s8("Jefe"), { name: "HMAC", hash: "SHA-256" }, ["sign"]), s8("what do ya want for nothing?")), "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843");
await is("PBKDF2", S.deriveBits({ name: "PBKDF2", hash: "SHA-1", salt: s8("salt"), iterations: 1 }, await raw(s8("password"), "PBKDF2", ["deriveBits"], false), 160), "0c60c80f961f0e71f3a9b524af6012062fe037a6");
await is("HKDF", S.deriveBits({ name: "HKDF", hash: "SHA-256", salt: un("000102030405060708090a0b0c"), info: un("f0f1f2f3f4f5f6f7f8f9") }, await raw(new Uint8Array(22).fill(11), "HKDF", ["deriveBits"], false), 336), "3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865");
const priv = await S.importKey("pkcs8", un("302e020100300506032b656e04220420a546e36bf0527c9d3b16154b82465edd62144c0ac1fc5a18506a2244ba449ac4"), "X25519", false, ["deriveBits"]);
await is("X25519", S.deriveBits({ name: "X25519", public: await raw("e6db6867583030db3594c1a424b15f7c726624ec26b3353b10a903a6d0ab1c4c", "X25519", []) }, priv, 256), "c3da55379de9c6908e94ea4df28d084f32eccf03491c71f754b4075577a28552");
return out.join("\n") || "all right";`)
	if got != "all right" {
		t.Error(got)
	}
}

// A page can't get at a key that it may not export, also not one it has got
// back from a clone or from the disk.
func TestLockedKeysStayLocked(t *testing.T) {
	got := runInPage(t, `
const { privateKey: k } = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, false, ["sign"]);
const seen = [];
for (const key of [k, structuredClone(k)]) {
	for (let o = key; o; o = Object.getPrototypeOf(o)) for (const n of Reflect.ownKeys(o)) { let v; try { v = JSON.stringify(key[n]); } catch {} seen.push(String(n), v); }
	seen.push(JSON.stringify(key), String(key._jwk), String(key._raw), String(key._k));
	for (const f of ["jwk", "pkcs8", "raw"]) await crypto.subtle.exportKey(f, key).then(() => seen.push("LEAK " + f), () => {});
}
return (globalThis.__internal === undefined && globalThis.__crypto === undefined ? "" : "LEAK host ") + (/"d":|LEAK|kty/.test(seen.join()) ? seen.join() : "locked");`)
	if got != "locked" {
		t.Error(got)
	}
}

// There is no authenticator: a right request ends in a clear no, and a wrong
// one in the error that Chrome has for it.
func TestPasskeysWithoutAuthenticator(t *testing.T) {
	got := runAt(t, "https://login.key.test/", `
const n = navigator.credentials, out = [], challenge = new Uint8Array(32);
const t = (name, f) => f().then((v) => out.push(name + ": " + v), (e) => out.push(name + ": " + e.name));
const make = { challenge, rp: { name: "x" }, user: { id: new Uint8Array(4), name: "a", displayName: "a" }, pubKeyCredParams: [{ type: "public-key", alg: -7 }] };
await t("get", () => n.get({ publicKey: { challenge } }));
await t("get above", () => n.get({ publicKey: { challenge, rpId: "key.test" } }));
await t("get other", () => n.get({ publicKey: { challenge, rpId: "example.org" } }));
await t("get tail", () => n.get({ publicKey: { challenge, rpId: "ey.test" } }));
await t("get wrong", () => n.get({ publicKey: {} }));
await t("get nothing", () => n.get());
await t("get password", () => n.get({ password: true }));
await t("aborted", () => n.get({ publicKey: { challenge }, signal: AbortSignal.abort() }));
const c = new AbortController(); setTimeout(() => c.abort(new RangeError("x")), 0);
await t("aborted later", () => n.get({ publicKey: { challenge }, signal: c.signal }));
await t("create", () => n.create({ publicKey: make }));
await t("create wrong", () => n.create({ publicKey: { challenge } }));
await t("can", () => PublicKeyCredential.isUserVerifyingPlatformAuthenticatorAvailable());
const o = PublicKeyCredential.parseRequestOptionsFromJSON({ challenge: "AAEC_-8", allowCredentials: [{ type: "public-key", id: "BBBB" }] });
out.push(new Uint8Array(o.challenge).join() + " " + o.allowCredentials[0].id.byteLength);
out.push(document.featurePolicy.allowsFeature("publickey-credentials-get"));
return out.join("\n");`)
	want := `get: NotAllowedError
get above: NotAllowedError
get other: SecurityError
get tail: SecurityError
get wrong: TypeError
get nothing: NotSupportedError
get password: null
aborted: AbortError
aborted later: RangeError
create: NotAllowedError
create wrong: TypeError
can: false
0,1,2,255,239 3
true`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// In the mode with Gomium's own name every site gets it, and everything a page
// can ask agrees with it. In the others no site does, also where people sign in.
func TestOwnNameAgrees(t *testing.T) {
	const ask = `
const g = document.createElement("canvas").getContext("webgl"), n = navigator, x = g.getExtension("WEBGL_debug_renderer_info");
return JSON.stringify([n.userAgent, n.appVersion, n.vendor, n.platform, JSON.stringify(n.userAgentData), typeof chrome, ...[g.VENDOR, g.RENDERER, g.VERSION, g.SHADING_LANGUAGE_VERSION, x.UNMASKED_VENDOR_WEBGL, x.UNMASKED_RENDERER_WEBGL].map((p) => g.getParameter(p))]);`
	m, err := mode.Builtin().Mode(mode.Today, "linux")
	if err != nil {
		t.Fatal(err)
	}
	f := fetch.New()
	f.SetMode(m)
	own := runWith(t, f, "https://key.test/", ask)
	if !strings.Contains(own, "Gomium/") {
		t.Errorf("no own name: %s", own)
	}
	for _, other := range []string{"Chrom", "Google", "ANGLE", "Apple", "Mac", "WebKit", "object"} {
		if strings.Contains(own, other) {
			t.Errorf("%q in %s", other, own)
		}
	}
	if other := runAt(t, "https://accounts.google.com/", ask); !strings.Contains(other, "ANGLE") || strings.Contains(other, "Gomium") {
		t.Errorf("another site hears %s", other)
	}
}

// localStorage holds five million characters and a bit, as in Chrome; what
// doesn't fit changes nothing.
func TestStorageIsLimited(t *testing.T) {
	got := runInPage(t, `
const L = localStorage, most = 5 * 1024 * 1024, out = [];
const t = (f) => { try { out.push(String(f())); } catch (e) { out.push(e.name); } };
t(() => L.setItem("k", "x".repeat(most)));
t(() => L.length);
t(() => L.setItem("k", "x".repeat(most - 1)));
t(() => L.setItem("a", ""));
t(() => L.setItem("k", "y"));
t(() => { L.a = "x".repeat(most - 3); return L.a.length; });
t(() => { L.a = "x".repeat(most); });
t(() => L.a.length);
t(() => { L.removeItem("a"); return L.setItem("b", "x".repeat(most - 3)); });
t(() => { L.clear(); return L.setItem("c", "x".repeat(most - 1)); });
t(() => L.getItem());
t(() => L.setItem("a"));
return out.join();`)
	if want := "QuotaExceededError,0,undefined,QuotaExceededError,undefined,5242877,QuotaExceededError,5242877,undefined,undefined,TypeError,TypeError"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
