package js

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/dom"
)

var (
	testCryptoOnce sync.Once
	testRSAKey     *rsa.PrivateKey
	testP256Key    *ecdsa.PrivateKey
	testP384Key    *ecdsa.PrivateKey
	testEdPub      ed25519.PublicKey
	testEdPriv     ed25519.PrivateKey
	testCryptoErr  error
)

func testKeys(t *testing.T) (*rsa.PrivateKey, *ecdsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	testCryptoOnce.Do(func() {
		testRSAKey, testCryptoErr = rsa.GenerateKey(rand.Reader, 2048)
		if testCryptoErr != nil {
			return
		}
		testP256Key, testCryptoErr = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if testCryptoErr != nil {
			return
		}
		testP384Key, testCryptoErr = ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if testCryptoErr != nil {
			return
		}
		testEdPub, testEdPriv, testCryptoErr = ed25519.GenerateKey(rand.Reader)
	})
	if testCryptoErr != nil {
		t.Fatal(testCryptoErr)
	}
	return testRSAKey, testP256Key, testP384Key, testEdPub, testEdPriv
}

func newCryptoRuntime(t *testing.T) *Runtime {
	t.Helper()
	rt, err := New(Options{Virtual: true})
	if err != nil {
		t.Fatalf("js.New: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	doc, err := dom.ParseString(`<!doctype html><html><body></body></html>`)
	if err != nil {
		t.Fatalf("dom.ParseString: %v", err)
	}
	BindDOM(rt, doc, nil)
	if err := rt.RunPrelude(); err != nil {
		t.Fatalf("RunPrelude: %v", err)
	}
	return rt
}

func evalAsyncJSON(t *testing.T, rt *Runtime, body string) map[string]any {
	t.Helper()
	src := fmt.Sprintf(`
		globalThis.__testDone = false;
		globalThis.__testOut = "";
		globalThis.__testErr = "";
		(async () => {
			%s
		})().then((v) => {
			globalThis.__testOut = JSON.stringify(v);
			globalThis.__testDone = true;
		}).catch((e) => {
			globalThis.__testErr = String(e && e.message ? e.message : e);
			globalThis.__testDone = true;
		});
	`, body)
	if err := rt.Eval(src, "crypto-test"); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	_ = rt.Settle(context.Background(), 0, time.Second)
	done, err := rt.EvalAny(`globalThis.__testDone`)
	if err != nil {
		t.Fatalf("EvalAny done: %v", err)
	}
	if done != true {
		t.Fatalf("async test did not complete")
	}
	errStr, _ := rt.EvalAny(`globalThis.__testErr`)
	if s, _ := errStr.(string); s != "" {
		t.Fatalf("JS async error: %s", s)
	}
	outStr, _ := rt.EvalAny(`globalThis.__testOut`)
	var res map[string]any
	if err := json.Unmarshal([]byte(fmt.Sprint(outStr)), &res); err != nil {
		t.Fatalf("unmarshal %q: %v", outStr, err)
	}
	return res
}

func TestCryptoSubtleRSAVerifyAndSign(t *testing.T) {
	rk, _, _, _, _ := testKeys(t)
	rt := newCryptoRuntime(t)

	msg := []byte("header.payload-for-rs256")
	sum := sha256.Sum256(msg)
	pkcsSig, err := rsa.SignPKCS1v15(rand.Reader, rk, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	pssSig, err := rsa.SignPSS(rand.Reader, rk, crypto.SHA256, sum[:], &rsa.PSSOptions{
		SaltLength: 32,
		Hash:       crypto.SHA256,
	})
	if err != nil {
		t.Fatal(err)
	}

	pubJWK, _ := json.Marshal(map[string]any{
		"kty": "RSA",
		"n":   base64.RawURLEncoding.EncodeToString(rk.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rk.E)).Bytes()),
	})
	privJWK, _ := json.Marshal(rsaPrivateToJWK(rk))

	res := evalAsyncJSON(t, rt, fmt.Sprintf(`
		const enc = new TextEncoder();
		const msg = enc.encode(%q);
		const badMsg = enc.encode("tampered");
		const b64ToU8 = (s) => {
			const bin = atob(s);
			const out = new Uint8Array(bin.length);
			for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
			return out;
		};
		const pkcsSig = b64ToU8(%q);
		const pssSig = b64ToU8(%q);
		const pubJwk = %s;
		const privJwk = %s;

		const pkcsPub = await crypto.subtle.importKey("jwk", pubJwk, { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" }, true, ["verify"]);
		const pkcsOk = await crypto.subtle.verify("RSASSA-PKCS1-v1_5", pkcsPub, pkcsSig, msg);
		const pkcsBad = await crypto.subtle.verify("RSASSA-PKCS1-v1_5", pkcsPub, pkcsSig, badMsg);

		const pssPub = await crypto.subtle.importKey("jwk", pubJwk, { name: "RSA-PSS", hash: "SHA-256" }, true, ["verify"]);
		const pssOk = await crypto.subtle.verify({ name: "RSA-PSS", saltLength: 32 }, pssPub, pssSig, msg);
		const pssBad = await crypto.subtle.verify({ name: "RSA-PSS", saltLength: 32 }, pssPub, pssSig, badMsg);

		const pkcsPriv = await crypto.subtle.importKey("jwk", privJwk, { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" }, false, ["sign"]);
		const signed = await crypto.subtle.sign("RSASSA-PKCS1-v1_5", pkcsPriv, msg);
		const roundtrip = await crypto.subtle.verify("RSASSA-PKCS1-v1_5", pkcsPub, signed, msg);

		return { pkcsType: pkcsPub.type, pkcsOk, pkcsBad, pssOk, pssBad, roundtrip };
	`, string(msg), base64.StdEncoding.EncodeToString(pkcsSig), base64.StdEncoding.EncodeToString(pssSig), string(pubJWK), string(privJWK)))

	if res["pkcsType"] != "public" || res["pkcsOk"] != true || res["pkcsBad"] != false ||
		res["pssOk"] != true || res["pssBad"] != false || res["roundtrip"] != true {
		t.Fatalf("unexpected RSA results: %+v", res)
	}
}

func TestCryptoSubtleECDSAJWKAndDPoP(t *testing.T) {
	_, p256, p384, _, _ := testKeys(t)
	rt := newCryptoRuntime(t)

	msg := []byte("header.payload-for-es256")
	sum256 := sha256.Sum256(msg)
	r256, s256, err := ecdsa.Sign(rand.Reader, p256, sum256[:])
	if err != nil {
		t.Fatal(err)
	}
	sig256 := make([]byte, 64)
	r256.FillBytes(sig256[:32])
	s256.FillBytes(sig256[32:])

	sum384 := sha512.Sum384(msg)
	r384, s384, err := ecdsa.Sign(rand.Reader, p384, sum384[:])
	if err != nil {
		t.Fatal(err)
	}
	sig384 := make([]byte, 96)
	r384.FillBytes(sig384[:48])
	s384.FillBytes(sig384[48:])

	jwk256, _ := ecPublicToJWK(&p256.PublicKey)
	jwk256JSON, _ := json.Marshal(jwk256)
	jwk384, _ := ecPublicToJWK(&p384.PublicKey)
	jwk384JSON, _ := json.Marshal(jwk384)

	res := evalAsyncJSON(t, rt, fmt.Sprintf(`
		const enc = new TextEncoder();
		const msg = enc.encode(%q);
		const badMsg = enc.encode("tampered");
		const b64ToU8 = (s) => {
			const bin = atob(s);
			const out = new Uint8Array(bin.length);
			for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
			return out;
		};

		const k256 = await crypto.subtle.importKey("jwk", %s, { name: "ECDSA", namedCurve: "P-256" }, true, ["verify"]);
		const ok256 = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, k256, b64ToU8(%q), msg);
		const bad256 = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, k256, b64ToU8(%q), badMsg);

		const k384 = await crypto.subtle.importKey("jwk", %s, { name: "ECDSA", namedCurve: "P-384" }, true, ["verify"]);
		const ok384 = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-384" }, k384, b64ToU8(%q), msg);
		const bad384 = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-384" }, k384, b64ToU8(%q), badMsg);

		// DPoP-style generateKey -> exportKey(jwk & spki) -> re-import -> sign -> verify
		const kp = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"]);
		const exportedJwk = await crypto.subtle.exportKey("jwk", kp.publicKey);
		const spki = await crypto.subtle.exportKey("spki", kp.publicKey);
		const reimported = await crypto.subtle.importKey("spki", spki, { name: "ECDSA", namedCurve: "P-256" }, true, ["verify"]);
		const sig = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, kp.privateKey, msg);
		const dpopOk = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, reimported, sig, msg);

		return { ok256, bad256, ok384, bad384, dpopOk, jwkKty: exportedJwk.kty, jwkCrv: exportedJwk.crv, sigLen: new Uint8Array(sig).length };
	`, string(msg), string(jwk256JSON), base64.StdEncoding.EncodeToString(sig256), base64.StdEncoding.EncodeToString(sig256),
		string(jwk384JSON), base64.StdEncoding.EncodeToString(sig384), base64.StdEncoding.EncodeToString(sig384)))

	if res["ok256"] != true || res["bad256"] != false || res["ok384"] != true || res["bad384"] != false ||
		res["dpopOk"] != true || res["jwkKty"] != "EC" || res["jwkCrv"] != "P-256" || res["sigLen"] != float64(64) {
		t.Fatalf("unexpected ECDSA results: %+v", res)
	}
}

func TestCryptoSubtleEd25519AndInvalidJWK(t *testing.T) {
	_, _, _, edPub, edPriv := testKeys(t)
	rt := newCryptoRuntime(t)

	msg := []byte("header.payload-for-eddsa")
	sig := ed25519.Sign(edPriv, msg)
	pubJWK, _ := json.Marshal(map[string]any{
		"kty": "OKP",
		"crv": "Ed25519",
		"x":   base64.RawURLEncoding.EncodeToString(edPub),
	})

	res := evalAsyncJSON(t, rt, fmt.Sprintf(`
		const enc = new TextEncoder();
		const msg = enc.encode(%q);
		const badMsg = enc.encode("tampered");
		const b64ToU8 = (s) => {
			const bin = atob(s);
			const out = new Uint8Array(bin.length);
			for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
			return out;
		};
		const sig = b64ToU8(%q);

		const pubKey = await crypto.subtle.importKey("jwk", %s, "Ed25519", true, ["verify"]);
		const okJwk = await crypto.subtle.verify("Ed25519", pubKey, sig, msg);
		const badJwk = await crypto.subtle.verify("Ed25519", pubKey, sig, badMsg);

		const rawPub = await crypto.subtle.importKey("raw", b64ToU8(%q), "Ed25519", true, ["verify"]);
		const okRaw = await crypto.subtle.verify("Ed25519", rawPub, sig, msg);

		const kp = await crypto.subtle.generateKey("Ed25519", true, ["sign", "verify"]);
		const genSig = await crypto.subtle.sign("Ed25519", kp.privateKey, msg);
		const okGen = await crypto.subtle.verify("Ed25519", kp.publicKey, genSig, msg);

		let badRejected = false;
		try {
			await crypto.subtle.importKey("jwk", { kty: "RSA", n: "!!!", e: "AQAB" }, { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" }, true, ["verify"]);
		} catch (_) {
			badRejected = true;
		}
		return { okJwk, badJwk, okRaw, okGen, badRejected };
	`, string(msg), base64.StdEncoding.EncodeToString(sig), string(pubJWK), base64.StdEncoding.EncodeToString(edPub)))

	if res["okJwk"] != true || res["badJwk"] != false || res["okRaw"] != true ||
		res["okGen"] != true || res["badRejected"] != true {
		t.Fatalf("unexpected Ed25519/invalid results: %+v", res)
	}
}

func TestCryptoSubtleWrapUnwrapKey(t *testing.T) {
	rt := newCryptoRuntime(t)
	res := evalAsyncJSON(t, rt, `
		const kek = await crypto.subtle.generateKey({ name: "AES-KW", length: 256 }, true, ["wrapKey", "unwrapKey"]);
		const target = await crypto.subtle.generateKey({ name: "AES-GCM", length: 256 }, true, ["encrypt", "decrypt"]);

		// 1. AES-KW raw wrap + unwrap + round-trip encrypt/decrypt
		const wrappedKW = await crypto.subtle.wrapKey("raw", target, kek, "AES-KW");
		const unwrappedKW = await crypto.subtle.unwrapKey("raw", wrappedKW, kek, "AES-KW", { name: "AES-GCM", length: 256 }, true, ["encrypt", "decrypt"]);
		const iv = new Uint8Array(12);
		const msg = new TextEncoder().encode("wrapped key works");
		const ct = await crypto.subtle.encrypt({ name: "AES-GCM", iv }, target, msg);
		const pt = new TextDecoder().decode(await crypto.subtle.decrypt({ name: "AES-GCM", iv }, unwrappedKW, ct));

		// 2. AES-KW tampered wrapped bytes must fail integrity check
		const bad = new Uint8Array(wrappedKW.slice(0));
		bad[0] ^= 0xff;
		let badKWRejected = false;
		try {
			await crypto.subtle.unwrapKey("raw", bad, kek, "AES-KW", { name: "AES-GCM", length: 256 }, true, ["decrypt"]);
		} catch (_) {
			badKWRejected = true;
		}

		// 3. AES-GCM JWK wrap + unwrap
		const gcmKek = await crypto.subtle.generateKey({ name: "AES-GCM", length: 256 }, true, ["wrapKey", "unwrapKey", "encrypt", "decrypt"]);
		const wiv = new Uint8Array(12).fill(7);
		const wrappedJWK = await crypto.subtle.wrapKey("jwk", target, gcmKek, { name: "AES-GCM", iv: wiv });
		const unwrappedJWK = await crypto.subtle.unwrapKey("jwk", wrappedJWK, gcmKek, { name: "AES-GCM", iv: wiv }, { name: "AES-GCM", length: 256 }, true, ["decrypt"]);
		const ptJWK = new TextDecoder().decode(await crypto.subtle.decrypt({ name: "AES-GCM", iv }, unwrappedJWK, ct));

		return { pt, badKWRejected, ptJWK, kwLen: wrappedKW.byteLength };
	`)

	if res["pt"] != "wrapped key works" || res["ptJWK"] != "wrapped key works" || res["badKWRejected"] != true || res["kwLen"] != float64(40) {
		t.Fatalf("unexpected wrapKey/unwrapKey results: %+v", res)
	}
}
