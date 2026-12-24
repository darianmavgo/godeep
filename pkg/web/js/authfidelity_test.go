package js

import (
	"testing"
)

func TestCryptoSubtleECDHDeriveBits(t *testing.T) {
	rt := newCryptoRuntime(t)
	res := evalAsyncJSON(t, rt, `
		const s = crypto.subtle;
		const a = await s.generateKey({name: "ECDH", namedCurve: "P-256"}, true, ["deriveKey", "deriveBits"]);
		const b = await s.generateKey({name: "ECDH", namedCurve: "P-256"}, true, ["deriveKey", "deriveBits"]);
		const raw = new Uint8Array(await s.exportKey("raw", a.publicKey));
		const jwk = await s.exportKey("jwk", a.publicKey);
		const ab = new Uint8Array(await s.deriveBits({name: "ECDH", public: b.publicKey}, a.privateKey, 256));
		const ba = new Uint8Array(await s.deriveBits({name: "ECDH", public: a.publicKey}, b.privateKey, 256));
		const imported = await s.importKey("raw", raw, {name: "ECDH", namedCurve: "P-256"}, true, []);
		const ib = new Uint8Array(await s.deriveBits({name: "ECDH", public: imported}, b.privateKey, 256));
		const hex = (u) => Array.from(u, (x) => x.toString(16).padStart(2, "0")).join("");
		return {
			rawLen: raw.length, raw0: raw[0], kty: jwk.kty, crv: jwk.crv,
			same: hex(ab) === hex(ba), importedSame: hex(ib) === hex(ab), len: ab.length,
			isKey: a.publicKey instanceof CryptoKey, type: a.privateKey.type, alg: a.publicKey.algorithm.name,
			tag: Object.prototype.toString.call(a.publicKey),
			subtleProto: crypto.subtle instanceof SubtleCrypto, cryptoProto: crypto instanceof Crypto,
			ownKeys: Object.keys(a.publicKey).length,
		};
	`)
	if res["rawLen"] != float64(65) || res["raw0"] != float64(4) || res["kty"] != "EC" || res["crv"] != "P-256" {
		t.Errorf("export: %v", res)
	}
	if res["same"] != true || res["importedSame"] != true || res["len"] != float64(32) {
		t.Errorf("ECDH shared secret: %v", res)
	}
	if res["isKey"] != true || res["type"] != "private" || res["alg"] != "ECDH" || res["tag"] != "[object CryptoKey]" {
		t.Errorf("CryptoKey shape: %v", res)
	}
	if res["subtleProto"] != true || res["cryptoProto"] != true || res["ownKeys"] != float64(0) {
		t.Errorf("interfaces: %v", res)
	}
}

func TestCryptoSubtleHKDFAndPBKDF2Vectors(t *testing.T) {
	rt := newCryptoRuntime(t)
	res := evalAsyncJSON(t, rt, `
		const s = crypto.subtle;
		const hex = (u) => Array.from(new Uint8Array(u), (x) => x.toString(16).padStart(2, "0")).join("");
		const unhex = (h) => new Uint8Array(h.match(/../g).map((x) => parseInt(x, 16)));
		// RFC 5869 test case 1.
		const ikm = await s.importKey("raw", new Uint8Array(22).fill(0x0b), "HKDF", false, ["deriveBits"]);
		const okm = await s.deriveBits({name: "HKDF", hash: "SHA-256", salt: unhex("000102030405060708090a0b0c"),
			info: unhex("f0f1f2f3f4f5f6f7f8f9")}, ikm, 42 * 8);
		// RFC 7914 / common PBKDF2-HMAC-SHA256 vector: "password", "salt", c=1.
		const pw = await s.importKey("raw", new TextEncoder().encode("password"), "PBKDF2", false, ["deriveBits", "deriveKey"]);
		const dk = await s.deriveBits({name: "PBKDF2", hash: "SHA-256", salt: new TextEncoder().encode("salt"), iterations: 1}, pw, 256);
		const aes = await s.deriveKey({name: "PBKDF2", hash: "SHA-256", salt: new TextEncoder().encode("salt"), iterations: 1},
			pw, {name: "AES-GCM", length: 256}, true, ["encrypt"]);
		const aesRaw = await s.exportKey("raw", aes);
		return {okm: hex(okm), dk: hex(dk), aes: hex(aesRaw)};
	`)
	if res["okm"] != "3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865" {
		t.Errorf("HKDF okm = %v", res["okm"])
	}
	const pb = "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"
	if res["dk"] != pb || res["aes"] != pb {
		t.Errorf("PBKDF2 = %v / deriveKey = %v", res["dk"], res["aes"])
	}
}

func TestEventIsTrustedOwnProperty(t *testing.T) {
	rt := newCryptoRuntime(t)
	var got map[string]any
	evalJSON(t, rt, `
		const e = new Event("x");
		const d = Object.getOwnPropertyDescriptor(e, "isTrusted");
		window._seen = null;
		window._kinds = [];
		window._order = [];
		const el = document.createElement("button");
		el.id = "btn-trust";
		document.body.appendChild(el);
		el.addEventListener("click", (ev) => { window._seen = ev.isTrusted; window._kinds.push(ev.constructor.name); });
		el.dispatchEvent(new MouseEvent("click"));
		window._synthetic = window._seen;
		["pointerover", "pointerenter", "mouseover", "mouseenter"].forEach((t) => el.addEventListener(t, (ev) => window._order.push(t + ":" + ev.isTrusted)));
		return {
			own: !!d, configurable: d && d.configurable, enumerable: d && d.enumerable, getter: !!(d && d.get),
			onProto: Object.prototype.hasOwnProperty.call(Event.prototype, "isTrusted"),
			value: e.isTrusted, synthetic: window._synthetic,
		};
	`, &got)
	// Trigger trusted click & hover via internal Go->JS bridge (no global __userInput on window).
	idNum, err := rt.Call("__idOfSelector", "#btn-trust")
	if err != nil {
		t.Fatalf("__idOfSelector: %v", err)
	}
	initJSON := `{"clientX":1,"clientY":2,"bubbles":true,"cancelable":true,"composed":true}`
	for _, c := range [][]any{{"__interactDown", idNum, initJSON, initJSON}, {"__interactUp", idNum, initJSON, initJSON}, {"__interactClick", idNum, initJSON}} {
		if _, err := rt.Call(c[0].(string), c[1:]...); err != nil {
			t.Fatalf("%v: %v", c[0], err)
		}
	}
	if _, err := rt.Call("__interactHover", 0, idNum, initJSON); err != nil {
		t.Fatalf("__interactHover: %v", err)
	}
	var after map[string]any
	evalJSON(t, rt, `return { trusted: window._seen, kinds: window._kinds, order: window._order };`, &after)
	got["trusted"] = after["trusted"]
	got["kinds"] = after["kinds"]
	got["order"] = after["order"]
	if got["own"] != true || got["configurable"] != false || got["enumerable"] != true || got["getter"] != true || got["onProto"] != false {
		t.Errorf("isTrusted descriptor: %v", got)
	}
	if got["value"] != false || got["synthetic"] != false || got["trusted"] != true {
		t.Errorf("isTrusted values: %v", got)
	}
	if k, _ := got["kinds"].([]any); len(k) != 2 || k[1] != "PointerEvent" {
		t.Errorf("trusted click should be a PointerEvent: %v", got["kinds"])
	}
	want := []string{"pointerover:true", "pointerenter:true", "mouseover:true", "mouseenter:true"}
	o, _ := got["order"].([]any)
	if len(o) != len(want) {
		t.Fatalf("hover order %v, want %v", o, want)
	}
	for i := range want {
		if o[i] != want[i] {
			t.Errorf("hover order %v, want %v", o, want)
			break
		}
	}
}

func TestCanvas2DFingerprintAPIs(t *testing.T) {
	rt := newCryptoRuntime(t)
	var got map[string]any
	evalJSON(t, rt, `
		const c = document.createElement("canvas");
		const ctx = c.getContext("2d");
		const g = ctx.createLinearGradient(0, 0, 10, 0);
		g.addColorStop(0, "#ff0000"); g.addColorStop(1, "blue");
		ctx.fillStyle = g;
		let rangeErr = "";
		try { g.addColorStop(2, "red"); } catch (e) { rangeErr = e.name; }
		ctx.beginPath(); ctx.moveTo(0, 0); ctx.bezierCurveTo(1, 2, 3, 4, 5, 6); ctx.quadraticCurveTo(1, 2, 3, 4);
		ctx.arcTo(0, 0, 5, 5, 2); ctx.ellipse(5, 5, 3, 2, 0, 0, Math.PI); ctx.roundRect(0, 0, 4, 4, 1);
		ctx.fillRect(0, 0, 2, 2);
		ctx.setLineDash([2, 3, 4]);
		ctx.save(); ctx.translate(10, 20); ctx.scale(2, 3);
		const m = ctx.getTransform();
		ctx.restore();
		const m2 = ctx.getTransform();
		const tm = ctx.measureText("hello");
		ctx.lineCap = "round";
		return {
			isGrad: ctx.fillStyle instanceof CanvasGradient, gradTag: Object.prototype.toString.call(g), rangeErr,
			dash: ctx.getLineDash(), m: [m.a, m.d, m.e, m.f], m2identity: m2.isIdentity,
			tmWidth: tm.width > 0, tmAscent: tm.actualBoundingBoxAscent > 0, tmIs: tm instanceof TextMetrics,
			lineCap: ctx.lineCap, lineJoin: ctx.lineJoin, comp: ctx.globalCompositeOperation,
			attrs: ctx.getContextAttributes(), lost: ctx.isContextLost(), inPath: ctx.isPointInPath(1, 1),
			radial: typeof ctx.createRadialGradient(0, 0, 1, 0, 0, 2).addColorStop,
			conic: typeof ctx.createConicGradient(0, 0, 0).addColorStop,
			pattern: ctx.createPattern(c, "repeat") instanceof CanvasPattern,
			ctxTag: Object.prototype.toString.call(ctx),
		};
	`, &got)
	if got["isGrad"] != true || got["gradTag"] != "[object CanvasGradient]" || got["rangeErr"] != "IndexSizeError" {
		t.Errorf("gradient: %v", got)
	}
	if d, _ := got["dash"].([]any); len(d) != 6 {
		t.Errorf("odd dash list should repeat: %v", got["dash"])
	}
	if m, _ := got["m"].([]any); len(m) != 4 || m[0] != float64(2) || m[1] != float64(3) || m[2] != float64(10) || m[3] != float64(20) {
		t.Errorf("transform %v", got["m"])
	}
	if got["m2identity"] != true || got["tmWidth"] != true || got["tmAscent"] != true || got["tmIs"] != true {
		t.Errorf("restore/measureText: %v", got)
	}
	if got["lineCap"] != "round" || got["lineJoin"] != "miter" || got["comp"] != "source-over" {
		t.Errorf("state accessors: %v", got)
	}
	if a, _ := got["attrs"].(map[string]any); a["alpha"] != true || a["colorSpace"] != "srgb" {
		t.Errorf("getContextAttributes: %v", got["attrs"])
	}
	if got["lost"] != false || got["inPath"] != false || got["radial"] != "function" || got["conic"] != "function" || got["pattern"] != true {
		t.Errorf("misc: %v", got)
	}
	if got["ctxTag"] != "[object CanvasRenderingContext2D]" {
		t.Errorf("ctx tag: %v", got["ctxTag"])
	}
}
