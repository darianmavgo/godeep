package passkey

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
)

func TestPlatformPasskeyCreateVerifyAndExtensions(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	p := NewPlatform(Options{Store: NewSettingsStore(st)})

	// Capabilities check.
	if a := p.Passkey("uvpaa", content.PasskeyRequest{}); a.State != "ok" {
		t.Fatalf("uvpaa = %+v, want ok", a)
	}
	if a := p.Passkey("cma", content.PasskeyRequest{}); a.State != "ok" {
		t.Fatalf("cma = %+v, want ok", a)
	}
	if a := p.Passkey("caps", content.PasskeyRequest{}); a.State != "ok" || a.Extensions["passkeyPlatformAuthenticator"] != true || a.Extensions["conditionalGet"] != true {
		t.Fatalf("caps = %+v", a)
	}

	// Create ES256 passkey with credProps + PRF + largeBlob.
	createReq := content.PasskeyRequest{
		ID:          "req-1",
		RP:          "example.com",
		Origin:      "https://example.com",
		Challenge:   []byte("challenge-create-123"),
		Algorithms:  []int{-7, -257},
		ResidentKey: "required",
	}
	createReq.User.ID = []byte("uid-alice")
	createReq.User.Name = "alice@example.com"
	createReq.User.DisplayName = "Alice"
	createReq.Extensions.CredProps = true
	createReq.Extensions.PRF = &content.PRFInput{First: []byte("salt-1")}
	createReq.Extensions.LargeBlob = "preferred"

	created := p.Passkey("create", createReq)
	if created.State != "ok" || created.Algorithm != -7 || len(created.ID) != 32 || len(created.Attestation) == 0 {
		t.Fatalf("create failed: %+v", created)
	}
	pubAny, err := x509.ParsePKIXPublicKey(created.PublicKey)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := pubAny.(*ecdsa.PublicKey)
	if !ok {
		t.Fatalf("expected *ecdsa.PublicKey, got %T", pubAny)
	}

	// Duplicate create with excludeCredentials must return "excluded".
	dupReq := createReq
	dupReq.ID = "req-dup"
	dupReq.Credentials = [][]byte{created.ID}
	if dup := p.Passkey("create", dupReq); dup.State != "excluded" {
		t.Fatalf("expected excluded, got %+v", dup)
	}

	// Discoverable sign-in (empty allowCredentials) + PRF + largeBlob write.
	getReq := content.PasskeyRequest{
		ID:           "req-get-1",
		RP:           "example.com",
		Origin:       "https://example.com",
		Challenge:    []byte("challenge-get-456"),
		Verification: "required",
	}
	getReq.Extensions.PRF = &content.PRFInput{First: []byte("salt-1")}
	getReq.Extensions.WriteBlob = []byte("my-secret-blob")

	got := p.Passkey("get", getReq)
	if got.State != "ok" || !slices.Equal(got.ID, created.ID) || string(got.UserHandle) != "uid-alice" {
		t.Fatalf("get failed: %+v", got)
	}

	// Cryptographically verify the WebAuthn ECDSA assertion signature!
	cdHash := sha256.Sum256(got.ClientData)
	signed := slices.Concat(got.Auth, cdHash[:])
	digest := sha256.Sum256(signed)
	if !ecdsa.VerifyASN1(pub, digest[:], got.Signature) {
		t.Fatal("WebAuthn ECDSA signature failed cryptographic verification")
	}

	// Verify PRF deterministic output matches create-time PRF output.
	createPRF := created.Extensions["prf"].(map[string]any)["results"].(map[string]any)["first"].([]byte)
	getPRF := got.Extensions["prf"].(map[string]any)["results"].(map[string]any)["first"].([]byte)
	if !slices.Equal(createPRF, getPRF) || len(getPRF) != 32 {
		t.Fatalf("PRF mismatch: create=%x get=%x", createPRF, getPRF)
	}

	// Verify largeBlob round-trip persisted in godeep.db.
	readReq := content.PasskeyRequest{
		ID:        "req-get-2",
		RP:        "example.com",
		Origin:    "https://example.com",
		Challenge: []byte("challenge-get-789"),
	}
	readReq.Extensions.ReadBlob = true
	got2 := p.Passkey("get", readReq)
	if got2.State != "ok" {
		t.Fatalf("readBlob get failed: %+v", got2)
	}
	blob := got2.Extensions["largeBlob"].(map[string]any)["blob"].([]byte)
	if string(blob) != "my-secret-blob" {
		t.Fatalf("largeBlob = %q, want my-secret-blob", blob)
	}

	// Signal API: signalUnknownCredential deletes the passkey from godeep.db.
	sigReq := content.PasskeyRequest{
		RP:          "example.com",
		Signal:      "unknown",
		Credentials: [][]byte{created.ID},
	}
	if a := p.Passkey("signal", sigReq); a.State != "ok" {
		t.Fatalf("signal unknown = %+v", a)
	}
	if after := p.Passkey("get", readReq); after.State != "no" {
		t.Fatalf("expected no matching passkey after signalUnknownCredential, got %+v", after)
	}
}

func TestPlatformPasskeyEndToEndInJSAndPromptApproval(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	var (
		mu      sync.Mutex
		prompts []*Prompt
	)
	plat := NewPlatform(Options{
		Store: NewSettingsStore(st),
		OnPrompt: func(pr *Prompt) {
			mu.Lock()
			prompts = append(prompts, pr)
			mu.Unlock()
			// Approve right away (simulates user clicking Create / Continue).
			pr.Approve(nil)
		},
	})

	html := `<!doctype html><html><body><script>
	async function run() {
		const uvpaa = await PublicKeyCredential.isUserVerifyingPlatformAuthenticatorAvailable();
		const cma = await PublicKeyCredential.isConditionalMediationAvailable();
		const caps = await PublicKeyCredential.getClientCapabilities();
		const challenge = new Uint8Array([1,2,3,4,5,6,7,8]);
		const cred = await navigator.credentials.create({
			publicKey: {
				challenge,
				rp: { id: "app.example", name: "App" },
				user: { id: new Uint8Array([9,8,7]), name: "darian@example.com", displayName: "Darian" },
				pubKeyCredParams: [{ type: "public-key", alg: -8 }, { type: "public-key", alg: -7 }],
				authenticatorSelection: { residentKey: "required", userVerification: "required" },
			}
		});
		const pubKey = cred.response.getPublicKey();
		const alg = cred.response.getPublicKeyAlgorithm();
		const got = await navigator.credentials.get({
			mediation: "conditional",
			publicKey: {
				challenge: new Uint8Array([10,11,12,13]),
				rpId: "app.example",
				userVerification: "required",
			}
		});
		const j = got.toJSON();
		return JSON.stringify({
			uvpaa, cma,
			capPasskey: caps.passkeyPlatformAuthenticator,
			alg,
			sameID: cred.id === got.id,
			pubLen: pubKey.byteLength,
			sigB64: j.response.signature,
			authB64: j.response.authenticatorData,
			cdB64: j.response.clientDataJSON,
			pubB64: cred.toJSON().response.publicKey,
		});
	}
	window.__res = "";
	run().then(r => { window.__res = r; }).catch(e => { window.__res = "ERR:" + e; });
	</script></body></html>`

	page, err := content.LoadHTMLWithOptions(t.Context(), "https://app.example/login", html, content.Options{
		Authenticators: plat,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()

	// Pump event loop until the async WebAuthn promises settle.
	var resJSON string
	for range 40 {
		page.Tick()
		v, err := page.EvalV8(t.Context(), `window.__res || ""`)
		if err == nil && strings.HasPrefix(v, "{") {
			resJSON = v
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if resJSON == "" {
		t.Fatal("WebAuthn JS flow did not complete")
	}
	var res struct {
		UVPAA      bool   `json:"uvpaa"`
		CMA        bool   `json:"cma"`
		CapPasskey bool   `json:"capPasskey"`
		Alg        int    `json:"alg"`
		SameID     bool   `json:"sameID"`
		PubLen     int    `json:"pubLen"`
		SigB64     string `json:"sigB64"`
		AuthB64    string `json:"authB64"`
		CDB64      string `json:"cdB64"`
		PubB64     string `json:"pubB64"`
	}
	if err := json.Unmarshal([]byte(resJSON), &res); err != nil {
		t.Fatalf("unmarshal %s: %v", resJSON, err)
	}
	if !res.UVPAA || !res.CMA || !res.CapPasskey || res.Alg != -8 || !res.SameID || res.PubLen == 0 {
		t.Fatalf("unexpected WebAuthn JS result: %+v", res)
	}

	// Verify Ed25519 signature from the JS toJSON() output!
	pubDER, _ := base64.RawURLEncoding.DecodeString(res.PubB64)
	authData, _ := base64.RawURLEncoding.DecodeString(res.AuthB64)
	cd, _ := base64.RawURLEncoding.DecodeString(res.CDB64)
	sig, _ := base64.RawURLEncoding.DecodeString(res.SigB64)
	pubAny, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	edPub := pubAny.(ed25519.PublicKey)
	cdHash := sha256.Sum256(cd)
	if !ed25519.Verify(edPub, slices.Concat(authData, cdHash[:]), sig) {
		t.Fatal("Ed25519 WebAuthn assertion signature failed verification")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 || prompts[0].Kind != "create" || prompts[1].Kind != "get" {
		t.Fatalf("expected create + get prompts, got %d", len(prompts))
	}
}
