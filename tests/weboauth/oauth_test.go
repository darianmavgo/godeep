// Package weboauth runs OAuth 2.0 (RFC 6749), PKCE (RFC 7636), OpenID
// Connect (Core 1.0, Form Post Response Mode) and RFC 6265bis cookie
// flows end to end over real loopback sockets: real net/http servers on
// 127.0.0.1:0 (never :0 or 0.0.0.0, so the Windows firewall never prompts
// and parallel agents never share a port), real TLS, real JSON Web Key
// Sets and real RS256/ES256 signatures made and checked with the standard
// library's crypto/rsa and crypto/ecdsa. Nothing is replayed or canned:
// every request crosses the kernel's TCP stack to a live handler.
//
//	go test -race -count=50 ./tests/weboauth/
//
// What this does not cover yet (docs/04-multi-agent-testing-workflow.md
// §3A): the authorization server here is this package's own implementation
// of the RFCs, not a certified third-party server binary (Dex, Keycloak,
// Hydra), and the client side is Go, not pkg/web running oidc-client-ts in
// a page. Browser-side SameSite enforcement on cross-site subrequests
// needs a real browser (headless Chrome via godev webref): Go's cookiejar
// does not enforce SameSite, and it treats 127.0.0.1 as a secure context,
// as browsers do, so Secure-only delivery is not visible on loopback.
// Popup/opener, silent iframe renew and
// live provider probes are still to do.
package weboauth

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"
)

var b64 = base64.RawURLEncoding

// listenLoopback is the only way servers here get a socket: an ephemeral
// port on the IPv4 loopback address.
func listenLoopback(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen 127.0.0.1:0: %v", err)
	}
	return l
}

func serve(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener = listenLoopback(t)
	s.Start()
	t.Cleanup(s.Close)
	return s
}

func serveTLS(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener = listenLoopback(t)
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// ---- PKCE (RFC 7636) ----

// newVerifier: 32 random bytes, base64url, 43 characters from the
// unreserved set (§4.1).
func newVerifier() string {
	b := make([]byte, 32)
	rand.Read(b)
	return b64.EncodeToString(b)
}

// s256: BASE64URL-ENCODE(SHA256(ASCII(code_verifier))) (§4.2).
func s256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return b64.EncodeToString(h[:])
}

func randToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return b64.EncodeToString(b)
}

// ---- the provider: authorization server, token endpoint, resource API ----

type client struct {
	redirectURI string
	idTokenAlg  string // id_token_signed_response_alg (OIDC Registration)
}

type grant struct {
	clientID, redirectURI, challenge, sub string
	expires                               time.Time
}

type provider struct {
	issuer string
	rsa    *rsa.PrivateKey
	ec     *ecdsa.PrivateKey

	mu      sync.Mutex
	clients map[string]client
	codes   map[string]grant
	tokens  map[string]string // access token -> sub
}

var (
	keysOnce sync.Once
	rsaKey   *rsa.PrivateKey
	ecKey    *ecdsa.PrivateKey
	keysErr  error
)

// signingKeys are made once per test binary: RSA-2048 generation under the
// race detector is slow, and -count=50 would repeat it 50 times.
func signingKeys(t *testing.T) (*rsa.PrivateKey, *ecdsa.PrivateKey) {
	t.Helper()
	keysOnce.Do(func() {
		rsaKey, keysErr = rsa.GenerateKey(rand.Reader, 2048)
		if keysErr == nil {
			ecKey, keysErr = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		}
	})
	if keysErr != nil {
		t.Fatal(keysErr)
	}
	return rsaKey, ecKey
}

func startProvider(t *testing.T) (*provider, *httptest.Server) {
	rk, ek := signingKeys(t)
	p := &provider{rsa: rk, ec: ek, clients: map[string]client{}, codes: map[string]grant{}, tokens: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /.well-known/jwks.json", p.jwks)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	mux.HandleFunc("GET /api/me", p.me)
	s := serve(t, mux)
	p.issuer = s.URL
	return p, s
}

func (p *provider) register(id string, c client) {
	p.mu.Lock()
	p.clients[id] = c
	p.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, code int, e, desc string) {
	writeJSON(w, code, map[string]string{"error": e, "error_description": desc})
}

func (p *provider) discovery(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"issuer":                                p.issuer,
		"authorization_endpoint":                p.issuer + "/authorize",
		"token_endpoint":                        p.issuer + "/token",
		"jwks_uri":                              p.issuer + "/.well-known/jwks.json",
		"response_types_supported":              []string{"code", "id_token"},
		"response_modes_supported":              []string{"query", "form_post"},
		"code_challenge_methods_supported":      []string{"S256"},
		"id_token_signing_alg_values_supported": []string{"RS256", "ES256"},
		"subject_types_supported":               []string{"public"},
	})
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n,omitempty"`
	E   string `json:"e,omitempty"`
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
}

func (p *provider) jwks(w http.ResponseWriter, r *http.Request) {
	pt, err := p.ec.PublicKey.Bytes() // 0x04 || X || Y
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, map[string][]jwk{"keys": {
		{Kty: "RSA", Kid: "rs1", Use: "sig", Alg: "RS256",
			N: b64.EncodeToString(p.rsa.N.Bytes()), E: b64.EncodeToString(big.NewInt(int64(p.rsa.E)).Bytes())},
		{Kty: "EC", Kid: "es1", Use: "sig", Alg: "ES256", Crv: "P-256",
			X: b64.EncodeToString(pt[1:33]), Y: b64.EncodeToString(pt[33:65])},
	}})
}

// authorize checks the client and redirect URI, then answers in the
// requested response mode: a 302 with code and state in the query, or an
// auto-submitting HTML form (form_post) carrying id_token and state.
func (p *provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p.mu.Lock()
	c, ok := p.clients[q.Get("client_id")]
	p.mu.Unlock()
	if !ok || q.Get("redirect_uri") != c.redirectURI {
		// Never redirect to an unverified URI (RFC 6749 §4.1.2.1).
		http.Error(w, "invalid client_id or redirect_uri", http.StatusBadRequest)
		return
	}
	state := q.Get("state")
	switch q.Get("response_type") {
	case "code":
		if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 {
			u, _ := url.Parse(c.redirectURI)
			u.RawQuery = url.Values{"error": {"invalid_request"}, "error_description": {"S256 code_challenge required"}, "state": {state}}.Encode()
			http.Redirect(w, r, u.String(), http.StatusFound)
			return
		}
		code := randToken()
		p.mu.Lock()
		p.codes[code] = grant{clientID: q.Get("client_id"), redirectURI: c.redirectURI, challenge: q.Get("code_challenge"), sub: "user-42", expires: time.Now().Add(time.Minute)}
		p.mu.Unlock()
		u, _ := url.Parse(c.redirectURI)
		u.RawQuery = url.Values{"code": {code}, "state": {state}}.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	case "id_token":
		if q.Get("response_mode") != "form_post" || q.Get("nonce") == "" {
			http.Error(w, "id_token requires response_mode=form_post and a nonce", http.StatusBadRequest)
			return
		}
		tok, err := p.idToken(c.idTokenAlg, q.Get("client_id"), "user-42", q.Get("nonce"), time.Now())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `<!DOCTYPE html><html><head><title>Submit This Form</title></head>`+
			`<body onload="javascript:document.forms[0].submit()">`+
			`<form method="post" action="%s"><input type="hidden" name="id_token" value="%s"/>`+
			`<input type="hidden" name="state" value="%s"/></form></body></html>`,
			html.EscapeString(c.redirectURI), html.EscapeString(tok), html.EscapeString(state))
	default:
		http.Error(w, "unsupported_response_type", http.StatusBadRequest)
	}
}

func (p *provider) token(w http.ResponseWriter, r *http.Request) {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		oauthError(w, 400, "invalid_request", "token requests are application/x-www-form-urlencoded, got "+ct)
		return
	}
	if err := r.ParseForm(); err != nil {
		oauthError(w, 400, "invalid_request", err.Error())
		return
	}
	f := r.PostForm
	if f.Get("grant_type") != "authorization_code" {
		oauthError(w, 400, "unsupported_grant_type", f.Get("grant_type"))
		return
	}
	p.mu.Lock()
	g, ok := p.codes[f.Get("code")]
	delete(p.codes, f.Get("code")) // one use, whatever happens next (RFC 6749 §4.1.2)
	p.mu.Unlock()
	switch {
	case !ok || time.Now().After(g.expires):
		oauthError(w, 400, "invalid_grant", "unknown, used or expired code")
		return
	case g.clientID != f.Get("client_id") || g.redirectURI != f.Get("redirect_uri"):
		oauthError(w, 400, "invalid_grant", "client_id or redirect_uri mismatch")
		return
	case f.Get("code_verifier") == "" || s256(f.Get("code_verifier")) != g.challenge:
		oauthError(w, 400, "invalid_grant", "code_verifier does not match code_challenge")
		return
	}
	at := randToken()
	p.mu.Lock()
	p.tokens[at] = g.sub
	p.mu.Unlock()
	writeJSON(w, 200, map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": 3600})
}

func (p *provider) me(w http.ResponseWriter, r *http.Request) {
	at, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	sub, known := p.tokens[at]
	p.mu.Unlock()
	if !ok || !known {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, 200, map[string]string{"sub": sub})
}

// ---- JWT (RFC 7515/7519) signing and verification ----

func signJWT(alg, kid string, claims map[string]any, rk *rsa.PrivateKey, ek *ecdsa.PrivateKey) (string, error) {
	hdr, _ := json.Marshal(map[string]string{"alg": alg, "typ": "JWT", "kid": kid})
	body, _ := json.Marshal(claims)
	input := b64.EncodeToString(hdr) + "." + b64.EncodeToString(body)
	h := sha256.Sum256([]byte(input))
	var sig []byte
	switch alg {
	case "RS256":
		s, err := rsa.SignPKCS1v15(rand.Reader, rk, crypto.SHA256, h[:])
		if err != nil {
			return "", err
		}
		sig = s
	case "ES256":
		r, s, err := ecdsa.Sign(rand.Reader, ek, h[:])
		if err != nil {
			return "", err
		}
		// JWS ES256 is R || S, each 32 bytes big-endian (RFC 7518 §3.4),
		// not ASN.1 DER.
		sig = make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
	default:
		return "", fmt.Errorf("alg %q", alg)
	}
	return input + "." + b64.EncodeToString(sig), nil
}

func (p *provider) idToken(alg, aud, sub, nonce string, now time.Time) (string, error) {
	kid := map[string]string{"RS256": "rs1", "ES256": "es1"}[alg]
	return signJWT(alg, kid, map[string]any{
		"iss": p.issuer, "sub": sub, "aud": aud, "nonce": nonce,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}, p.rsa, p.ec)
}

// fetchJWKS follows discovery to jwks_uri, the way a relying party finds
// the keys: nothing about the provider is known but its issuer URL.
func fetchJWKS(hc *http.Client, issuer string) (map[string]jwk, error) {
	var disc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := getJSON(hc, issuer+"/.well-known/openid-configuration", &disc); err != nil {
		return nil, err
	}
	if disc.Issuer != issuer {
		return nil, fmt.Errorf("discovery issuer %q, want %q", disc.Issuer, issuer)
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := getJSON(hc, disc.JWKSURI, &set); err != nil {
		return nil, err
	}
	out := map[string]jwk{}
	for _, k := range set.Keys {
		out[k.Kid] = k
	}
	return out, nil
}

func getJSON(hc *http.Client, u string, v any) error {
	resp, err := hc.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return fmt.Errorf("GET %s: Content-Type %q", u, ct)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

type idClaims struct {
	Iss   string `json:"iss"`
	Sub   string `json:"sub"`
	Aud   string `json:"aud"`
	Nonce string `json:"nonce"`
	Iat   int64  `json:"iat"`
	Exp   int64  `json:"exp"`
}

// verifyIDToken checks the signature with the key the header names, that
// the key's own alg matches the header's (no algorithm confusion, no
// "none"), then the OIDC Core §3.1.3.7 claims.
func verifyIDToken(tok string, keys map[string]jwk, issuer, aud, nonce string, now time.Time) (*idClaims, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a compact JWS")
	}
	var hdr struct{ Alg, Kid string }
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	k, ok := keys[hdr.Kid]
	if !ok {
		return nil, fmt.Errorf("unknown kid %q", hdr.Kid)
	}
	if hdr.Alg != k.Alg {
		return nil, fmt.Errorf("alg %q does not match key %s (%s)", hdr.Alg, k.Kid, k.Alg)
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("signature: %w", err)
	}
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch {
	case hdr.Alg == "RS256" && k.Kty == "RSA":
		n, err1 := b64.DecodeString(k.N)
		e, err2 := b64.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			return nil, errors.New("bad RSA JWK")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, h[:], sig); err != nil {
			return nil, fmt.Errorf("RS256: %w", err)
		}
	case hdr.Alg == "ES256" && k.Kty == "EC" && k.Crv == "P-256":
		x, err1 := b64.DecodeString(k.X)
		y, err2 := b64.DecodeString(k.Y)
		if err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
			return nil, errors.New("bad EC JWK")
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			return nil, err
		}
		if len(sig) != 64 {
			return nil, fmt.Errorf("ES256 signature is %d bytes, want 64", len(sig))
		}
		if !ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			return nil, errors.New("ES256: verification failed")
		}
	default:
		return nil, fmt.Errorf("unsupported alg %q for %s key", hdr.Alg, k.Kty)
	}
	var c idClaims
	pb, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("payload: %w", err)
	}
	if err := json.Unmarshal(pb, &c); err != nil {
		return nil, fmt.Errorf("payload: %w", err)
	}
	switch {
	case c.Iss != issuer:
		return nil, fmt.Errorf("iss %q", c.Iss)
	case c.Aud != aud:
		return nil, fmt.Errorf("aud %q", c.Aud)
	case c.Nonce != nonce:
		return nil, fmt.Errorf("nonce %q", c.Nonce)
	case now.Unix() >= c.Exp:
		return nil, errors.New("expired")
	}
	return &c, nil
}

// noRedirects lets a client see the authorization server's 302 itself.
func noRedirects(hc *http.Client) *http.Client {
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// ---- TestOAuthAuthCodePKCE ----

func TestPKCES256Vector(t *testing.T) {
	// RFC 7636 Appendix B.
	if got := s256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("S256 = %s", got)
	}
	v := newVerifier()
	if len(v) < 43 || len(v) > 128 || strings.Trim(v, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~") != "" {
		t.Fatalf("verifier %q is not 43-128 unreserved characters", v)
	}
}

func TestOAuthAuthCodePKCE(t *testing.T) {
	p, srv := startProvider(t)
	// The relying party's callback is a real server too, so redirect_uri
	// names a live loopback endpoint (RFC 8252 §7.3).
	cb := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	redirectURI := cb.URL + "/callback"
	p.register("app", client{redirectURI: redirectURI})
	hc := noRedirects(srv.Client())

	authorize := func(state, verifier string) *http.Response {
		t.Helper()
		q := url.Values{
			"response_type": {"code"}, "client_id": {"app"}, "redirect_uri": {redirectURI},
			"scope": {"openid profile"}, "state": {state},
			"code_challenge": {s256(verifier)}, "code_challenge_method": {"S256"},
		}
		resp, err := hc.Get(srv.URL + "/authorize?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	// callback parses the redirect and validates state, as the client must
	// (RFC 6749 §10.12): a response whose state is not ours is dropped.
	callback := func(resp *http.Response, wantState string) (string, error) {
		if resp.StatusCode != http.StatusFound {
			return "", fmt.Errorf("authorize: %s, want 302", resp.Status)
		}
		loc, err := url.Parse(resp.Header.Get("Location"))
		if err != nil {
			return "", err
		}
		if got := loc.Scheme + "://" + loc.Host + loc.Path; got != redirectURI {
			return "", fmt.Errorf("redirected to %s, want %s", got, redirectURI)
		}
		if e := loc.Query().Get("error"); e != "" {
			return "", errors.New(e)
		}
		if loc.Query().Get("state") != wantState {
			return "", fmt.Errorf("state %q, want %q", loc.Query().Get("state"), wantState)
		}
		return loc.Query().Get("code"), nil
	}
	exchange := func(code, verifier, contentType string) (int, map[string]any) {
		t.Helper()
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI}, "client_id": {"app"}, "code_verifier": {verifier}}
		req, _ := http.NewRequest("POST", srv.URL+"/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", contentType)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("token response Cache-Control %q, want no-store (RFC 6749 §5.1)", resp.Header.Get("Cache-Control"))
		}
		var body map[string]any
		json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body
	}
	const form = "application/x-www-form-urlencoded"

	// The good flow: authorize, state checked, token exchanged with the
	// verifier, then a Bearer call.
	state, verifier := randToken(), newVerifier()
	code, err := callback(authorize(state, verifier), state)
	if err != nil || code == "" {
		t.Fatalf("callback: code %q, %v", code, err)
	}
	if cb2, err := http.Get(redirectURI + "?code=" + url.QueryEscape(code)); err != nil || cb2.StatusCode != 204 {
		t.Fatalf("redirect_uri is not a live endpoint: %v", err)
	} else {
		cb2.Body.Close()
	}
	st, tok := exchange(code, verifier, form)
	if st != 200 || tok["token_type"] != "Bearer" || tok["access_token"] == "" {
		t.Fatalf("token exchange: %d %v", st, tok)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+tok["access_token"].(string))
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var me map[string]string
	json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if resp.StatusCode != 200 || me["sub"] != "user-42" {
		t.Fatalf("Bearer API call: %s %v", resp.Status, me)
	}
	resp, err = hc.Get(srv.URL + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("API without a token: %s %q, want 401 with a Bearer challenge", resp.Status, resp.Header.Get("WWW-Authenticate"))
	}

	// The code is single use.
	if st, body := exchange(code, verifier, form); st != 400 || body["error"] != "invalid_grant" {
		t.Errorf("reused code: %d %v, want 400 invalid_grant", st, body)
	}

	// A wrong code_verifier is refused, and so is a missing one.
	for _, bad := range []string{newVerifier(), ""} {
		s := randToken()
		c, err := callback(authorize(s, verifier), s)
		if err != nil {
			t.Fatal(err)
		}
		if st, body := exchange(c, bad, form); st != 400 || body["error"] != "invalid_grant" {
			t.Errorf("code_verifier %q: %d %v, want 400 invalid_grant", bad, st, body)
		}
	}

	// The token request must be form-encoded.
	s := randToken()
	c, _ := callback(authorize(s, verifier), s)
	if st, body := exchange(c, verifier, "application/json"); st != 400 || body["error"] != "invalid_request" {
		t.Errorf("JSON token request: %d %v, want 400 invalid_request", st, body)
	}

	// A response carrying someone else's state is rejected by the client.
	if _, err := callback(authorize(randToken(), verifier), state); err == nil {
		t.Error("callback accepted a mismatched state")
	}

	// An unregistered redirect_uri gets an error page, never a redirect.
	q := url.Values{"response_type": {"code"}, "client_id": {"app"}, "redirect_uri": {"http://127.0.0.1:1/elsewhere"}, "state": {"x"},
		"code_challenge": {s256(verifier)}, "code_challenge_method": {"S256"}}
	resp, err = hc.Get(srv.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 || resp.Header.Get("Location") != "" {
		t.Errorf("unregistered redirect_uri: %s Location %q", resp.Status, resp.Header.Get("Location"))
	}

	// Without S256 PKCE the error goes back to the client with its state.
	q.Set("redirect_uri", redirectURI)
	q.Del("code_challenge")
	resp, err = hc.Get(srv.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := callback(resp, "x"); err == nil || err.Error() != "invalid_request" {
		t.Errorf("authorize without code_challenge: %v, want invalid_request", err)
	}
}

// ---- TestOIDCFormPostAndJWTVerify ----

// formPost reads the provider's auto-submitting form: its action, method
// and hidden fields, and that the body submits it on load.
func formPost(t *testing.T, r io.Reader) (action string, fields url.Values) {
	t.Helper()
	doc, err := html.Parse(r)
	if err != nil {
		t.Fatal(err)
	}
	fields = url.Values{}
	var onload, method string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			attr := map[string]string{}
			for _, a := range n.Attr {
				attr[a.Key] = a.Val
			}
			switch n.Data {
			case "body":
				onload = attr["onload"]
			case "form":
				action, method = attr["action"], attr["method"]
			case "input":
				if attr["type"] == "hidden" {
					fields.Set(attr["name"], attr["value"])
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if !strings.Contains(onload, "document.forms[0].submit()") {
		t.Errorf("body onload %q does not submit the form", onload)
	}
	if !strings.EqualFold(method, "post") {
		t.Errorf("form method %q, want post", method)
	}
	return action, fields
}

func TestOIDCFormPostAndJWTVerify(t *testing.T) {
	p, srv := startProvider(t)
	hc := srv.Client()

	// The relying party: a real server that receives the form POST,
	// fetches the provider's keys through discovery and verifies the
	// id_token. It knows only the issuer URL.
	type session struct{ nonce, state, clientID string }
	var mu sync.Mutex
	sessions := map[string]session{} // state -> session
	rp := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			http.Error(w, "form_post wants a form-encoded POST", 405)
			return
		}
		r.ParseForm()
		mu.Lock()
		s, ok := sessions[r.PostForm.Get("state")]
		delete(sessions, r.PostForm.Get("state"))
		mu.Unlock()
		if !ok {
			http.Error(w, "unknown state", 400)
			return
		}
		keys, err := fetchJWKS(hc, p.issuer)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		c, err := verifyIDToken(r.PostForm.Get("id_token"), keys, p.issuer, s.clientID, s.nonce, time.Now())
		if err != nil {
			http.Error(w, err.Error(), 401)
			return
		}
		fmt.Fprint(w, c.Sub)
	}))
	redirectURI := rp.URL + "/cb"
	p.register("rs-app", client{redirectURI: redirectURI, idTokenAlg: "RS256"})
	p.register("es-app", client{redirectURI: redirectURI, idTokenAlg: "ES256"})

	for _, tc := range []struct{ clientID, alg string }{{"rs-app", "RS256"}, {"es-app", "ES256"}} {
		t.Run(tc.alg, func(t *testing.T) {
			state, nonce := randToken(), randToken()
			mu.Lock()
			sessions[state] = session{nonce: nonce, state: state, clientID: tc.clientID}
			mu.Unlock()
			q := url.Values{"response_type": {"id_token"}, "response_mode": {"form_post"}, "client_id": {tc.clientID},
				"redirect_uri": {redirectURI}, "scope": {"openid"}, "state": {state}, "nonce": {nonce}}
			resp, err := hc.Get(srv.URL + "/authorize?" + q.Encode())
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
				t.Fatalf("form_post response: %s %q", resp.Status, resp.Header.Get("Content-Type"))
			}
			action, fields := formPost(t, resp.Body)
			resp.Body.Close()
			if action != redirectURI || fields.Get("state") != state || fields.Get("id_token") == "" {
				t.Fatalf("form: action %q fields %v", action, fields)
			}
			tok := fields.Get("id_token")
			hb, _ := b64.DecodeString(strings.Split(tok, ".")[0])
			if !bytes.Contains(hb, []byte(`"alg":"`+tc.alg+`"`)) {
				t.Fatalf("id_token header %s, want alg %s", hb, tc.alg)
			}

			// Submit the form the way the browser's onload would.
			resp, err = http.PostForm(action, fields)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 || string(body) != "user-42" {
				t.Fatalf("relying party: %s %q", resp.Status, body)
			}

			// Replaying the same form is refused: the state was consumed.
			resp, err = http.PostForm(action, fields)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 400 {
				t.Errorf("replayed form_post: %s, want 400", resp.Status)
			}

			// Tampering with the real token, checked against the real JWKS.
			keys, err := fetchJWKS(hc, p.issuer)
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(tok, ".")
			now := time.Now()
			if _, err := verifyIDToken(tok, keys, p.issuer, tc.clientID, nonce, now); err != nil {
				t.Fatalf("good token: %v", err)
			}
			evil, _ := json.Marshal(map[string]any{"iss": p.issuer, "sub": "admin", "aud": tc.clientID, "nonce": nonce, "exp": now.Add(time.Hour).Unix()})
			otherKid := map[string]string{"RS256": "es1", "ES256": "rs1"}[tc.alg]
			noneHdr := b64.EncodeToString([]byte(`{"alg":"none","kid":"` + map[string]string{"RS256": "rs1", "ES256": "es1"}[tc.alg] + `"}`))
			swapHdr := b64.EncodeToString([]byte(`{"alg":"` + tc.alg + `","kid":"` + otherKid + `"}`))
			sig, _ := b64.DecodeString(parts[2])
			sig[len(sig)/2] ^= 1
			for name, bad := range map[string]string{
				"payload swapped": parts[0] + "." + b64.EncodeToString(evil) + "." + parts[2],
				"signature bit":   parts[0] + "." + parts[1] + "." + b64.EncodeToString(sig),
				"alg none":        noneHdr + "." + parts[1] + ".",
				"other key's kid": swapHdr + "." + parts[1] + "." + parts[2],
				"not a JWS":       parts[0] + "." + parts[1],
			} {
				if _, err := verifyIDToken(bad, keys, p.issuer, tc.clientID, nonce, now); err == nil {
					t.Errorf("%s: accepted", name)
				}
			}
			for name, check := range map[string]func() error{
				"wrong nonce":    func() error { _, err := verifyIDToken(tok, keys, p.issuer, tc.clientID, "other", now); return err },
				"wrong audience": func() error { _, err := verifyIDToken(tok, keys, p.issuer, "other-app", nonce, now); return err },
				"wrong issuer": func() error {
					_, err := verifyIDToken(tok, keys, "https://127.0.0.1:1", tc.clientID, nonce, now)
					return err
				},
				"expired": func() error {
					_, err := verifyIDToken(tok, keys, p.issuer, tc.clientID, nonce, now.Add(time.Hour))
					return err
				},
			} {
				if check() == nil {
					t.Errorf("%s: accepted", name)
				}
			}
		})
	}

	// form_post without a nonce is refused by the provider.
	q := url.Values{"response_type": {"id_token"}, "response_mode": {"form_post"}, "client_id": {"rs-app"}, "redirect_uri": {redirectURI}, "state": {"s"}}
	resp, err := hc.Get(srv.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("id_token without nonce: %s, want 400", resp.Status)
	}
}

// ---- TestOAuthSameSiteCookies ----

func TestOAuthSameSiteCookies(t *testing.T) {
	setCookies := []*http.Cookie{
		{Name: "session", Value: randToken(), Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode},
		{Name: "xsite", Value: "embed", Path: "/", Secure: true, SameSite: http.SameSiteNoneMode},
		{Name: "csrf", Value: randToken(), Path: "/", Secure: true, SameSite: http.SameSiteStrictMode},
		{Name: "theme", Value: "dark", Path: "/", SameSite: http.SameSiteLaxMode},
	}
	seen := func(r *http.Request) string {
		var names []string
		for _, c := range r.Cookies() {
			names = append(names, c.Name)
		}
		return strings.Join(names, ",")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.Version < tls.VersionTLS12 {
			http.Error(w, "TLS 1.2+ required", 400)
			return
		}
		for _, c := range setCookies {
			http.SetCookie(w, c)
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, seen(r)) })
	tlsSrv := serveTLS(t, mux)
	plain := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, seen(r)) }))

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	hc := tlsSrv.Client() // trusts this server's certificate, nothing else
	hc.Jar = jar

	resp, err := hc.Get(tlsSrv.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 || resp.TLS == nil || !resp.TLS.HandshakeComplete {
		t.Fatalf("login over TLS: %s, TLS %v", resp.Status, resp.TLS != nil)
	}

	// The attributes as written on the wire, then as parsed back.
	raw := map[string]string{}
	for _, line := range resp.Header.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(line)
		if err != nil {
			t.Fatalf("Set-Cookie %q: %v", line, err)
		}
		raw[c.Name] = line
		for _, want := range setCookies {
			if want.Name != c.Name {
				continue
			}
			if c.HttpOnly != want.HttpOnly || c.Secure != want.Secure || c.SameSite != want.SameSite || c.Path != "/" {
				t.Errorf("%s parsed as HttpOnly=%v Secure=%v SameSite=%v Path=%q from %q", c.Name, c.HttpOnly, c.Secure, c.SameSite, c.Path, line)
			}
		}
	}
	for name, attrs := range map[string][]string{
		"session": {"HttpOnly", "Secure", "SameSite=Lax"},
		"xsite":   {"Secure", "SameSite=None"},
		"csrf":    {"Secure", "SameSite=Strict"},
		"theme":   {"SameSite=Lax"},
	} {
		line, ok := raw[name]
		if !ok {
			t.Errorf("no Set-Cookie for %s", name)
			continue
		}
		for _, a := range attrs {
			if !strings.Contains(line, "; "+a) {
				t.Errorf("Set-Cookie %q lacks %q", line, a)
			}
		}
	}
	// SameSite=None is only valid with Secure (RFC 6265bis §4.1.2.7).
	if l := raw["xsite"]; !strings.Contains(l, "Secure") {
		t.Errorf("SameSite=None without Secure: %q", l)
	}
	for _, name := range []string{"xsite", "csrf", "theme"} {
		if strings.Contains(raw[name], "HttpOnly") {
			t.Errorf("%s should be readable by scripts: %q", name, raw[name])
		}
	}

	get := func(hc *http.Client, u string) string {
		t.Helper()
		resp, err := hc.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	// Over TLS every cookie comes back.
	if got := get(hc, tlsSrv.URL+"/whoami"); got != "session,xsite,csrf,theme" {
		t.Errorf("cookies sent over https: %q", got)
	}
	// Cookies don't isolate by port (RFC 6265 §8.5), so the jar offers them
	// to the plain-http server on the same 127.0.0.1. Loopback is a
	// "potentially trustworthy" origin (W3C Secure Contexts §3.2), so
	// browsers, and Go's cookiejar with them, send Secure cookies to
	// http://127.0.0.1 too. Keeping Secure cookies off cleartext can only be
	// seen with a non-loopback host, which this suite never binds.
	plainClient := &http.Client{Jar: jar}
	if got := get(plainClient, plain.URL+"/"); got != "session,xsite,csrf,theme" {
		t.Errorf("cookies sent to http://127.0.0.1 (a secure context): %q", got)
	}
}
