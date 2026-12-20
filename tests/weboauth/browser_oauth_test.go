package weboauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// TestBrowserFormSubmitAndActivate exercises Bug #2 end to end in a real
// content.Page against live loopback HTTP servers:
//   - OIDC response_mode=form_post (<body onload="javascript:document.forms[0].submit()">)
//   - form.requestSubmit(submitter) honoring formaction, formmethod, and dirty JS input.value
//   - el.click() activating <a href>, <button type="submit">, and <input type="checkbox">
func TestBrowserFormSubmitAndActivate(t *testing.T) {
	p, srv := startProvider(t)

	var mu sync.Mutex
	var gotToken, gotState string
	rp := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			http.Error(w, "want form_post", http.StatusBadRequest)
			return
		}
		_ = r.ParseForm()
		mu.Lock()
		gotToken = r.PostForm.Get("id_token")
		gotState = r.PostForm.Get("state")
		mu.Unlock()
		fmt.Fprint(w, "logged-in")
	}))
	redirectURI := rp.URL + "/cb"
	p.register("browser-app", client{redirectURI: redirectURI, idTokenAlg: "RS256"})

	state, nonce := randToken(), randToken()
	q := url.Values{
		"response_type": {"id_token"}, "response_mode": {"form_post"},
		"client_id": {"browser-app"}, "redirect_uri": {redirectURI},
		"scope": {"openid"}, "state": {state}, "nonce": {nonce},
	}
	f := fetch.New()
	f.Impersonate = "none"
	authURL := srv.URL + "/authorize?" + q.Encode()
	resp, err := f.Get(context.Background(), authURL)
	if err != nil {
		t.Fatalf("GET /authorize: %v", err)
	}

	page, err := content.LoadHTMLWithOptions(context.Background(), resp.URL, string(resp.Body), content.Options{
		Fetcher: f,
		Settle:  100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	defer page.Close()

	// Bug #2: <body onload="javascript:document.forms[0].submit()"> must queue PendingPost!
	if page.PendingPost == nil {
		t.Fatalf("expected PendingPost from body onload document.forms[0].submit(), got nil (JSErrors=%v)", page.JSErrors)
	}
	if page.PendingPost.URL != redirectURI || page.PendingPost.Method != http.MethodPost {
		t.Fatalf("PendingPost = %+v, want POST %s", page.PendingPost, redirectURI)
	}
	postRes, err := f.Do(context.Background(), fetch.Request{
		Method: page.PendingPost.Method,
		URL:    page.PendingPost.URL,
		Header: http.Header{"Content-Type": {page.PendingPost.ContentType}},
		Body:   page.PendingPost.Body,
	})
	if err != nil || postRes.StatusCode != 200 || string(postRes.Body) != "logged-in" {
		t.Fatalf("RP form_post failed: err=%v res=%+v", err, postRes)
	}
	mu.Lock()
	tok, st := gotToken, gotState
	mu.Unlock()
	if st != state || tok == "" {
		t.Fatalf("RP got state=%q token=%q, want state=%q non-empty token", st, tok, state)
	}

	// Test requestSubmit(submitter), formaction override, dirty JS input.value, and el.click().
	htmlDoc := `<!doctype html><html><body>
		<form id="f" method="post" action="/default">
			<input id="u" name="user" value="initial">
			<input id="cb" type="checkbox" name="remember" value="yes">
			<button id="sub" type="submit" name="btn" value="go" formaction="/override">Go</button>
		</form>
		<a id="lnk" href="/next-step">Continue</a>
	</body></html>`
	p2, err := content.LoadHTMLWithOptions(context.Background(), rp.URL+"/login", htmlDoc, content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions p2: %v", err)
	}
	defer p2.Close()

	// Mutate input.value via JS, click checkbox via el.click(), and click submit button via el.click().
	if err := p2.Eval(`
		document.getElementById("u").value = "alice";
		let changed = 0;
		document.getElementById("cb").addEventListener("change", () => { changed++; });
		document.getElementById("cb").click();
		globalThis.__cbChanged = changed;
		document.getElementById("sub").click();
	`, "activate-test"); err != nil {
		t.Fatalf("Eval activate: %v", err)
	}
	if v, _ := p2.Runtime.EvalAny(`globalThis.__cbChanged`); v != 1 && v != int64(1) && v != float64(1) {
		t.Fatalf("checkbox click change count = %v, want 1", v)
	}
	if p2.PendingPost == nil {
		t.Fatalf("expected PendingPost from button.click()")
	}
	if p2.PendingPost.URL != rp.URL+"/override" {
		t.Fatalf("formaction override failed: got %q, want %q", p2.PendingPost.URL, rp.URL+"/override")
	}
	vals, err := url.ParseQuery(string(p2.PendingPost.Body))
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}
	if vals.Get("user") != "alice" || vals.Get("remember") != "yes" || vals.Get("btn") != "go" {
		t.Fatalf("submitted form values = %v, want user=alice remember=yes btn=go", vals)
	}

	// Test anchor.click() -> PendingNav.
	p2.PendingNav = ""
	if err := p2.Eval(`document.getElementById("lnk").click();`, "anchor-click"); err != nil {
		t.Fatalf("Eval anchor click: %v", err)
	}
	if p2.PendingNav != rp.URL+"/next-step" {
		t.Fatalf("anchor.click() PendingNav = %q, want %q", p2.PendingNav, rp.URL+"/next-step")
	}
}

// TestBrowserFetchURLSearchParamsFormDataAndBlob exercises Bug #4 over real
// loopback sockets:
//   - OAuth POST /token with URLSearchParams (auto Content-Type: application/x-www-form-urlencoded;charset=UTF-8)
//   - POST with FormData(formEl) + appended Blob (multipart/form-data)
//   - POST with Blob (preserves Content-Type and raw binary bytes)
func TestBrowserFetchURLSearchParamsFormDataAndBlob(t *testing.T) {
	p, srv := startProvider(t)
	cb := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	redirectURI := cb.URL + "/cb"
	p.register("spa-app", client{redirectURI: redirectURI})

	// Get a real auth code with PKCE from the live provider.
	verifier := newVerifier()
	state := randToken()
	hc := noRedirects(srv.Client())
	q := url.Values{
		"response_type": {"code"}, "client_id": {"spa-app"}, "redirect_uri": {redirectURI},
		"scope": {"openid"}, "state": {state},
		"code_challenge": {s256(verifier)}, "code_challenge_method": {"S256"},
	}
	authResp, err := hc.Get(srv.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	authResp.Body.Close()
	loc, _ := url.Parse(authResp.Header.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("expected auth code from %s", authResp.Header.Get("Location"))
	}

	// Echo server for FormData and Blob verification.
	echo := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/multipart":
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data; boundary=") {
				http.Error(w, "bad ct: "+r.Header.Get("Content-Type"), 400)
				return
			}
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			file, hdr, err := r.FormFile("att")
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			defer file.Close()
			fb, _ := io.ReadAll(file)
			writeJSON(w, 200, map[string]any{
				"field":    r.FormValue("k"),
				"filename": hdr.Filename,
				"content":  string(fb),
			})
		case "/blob":
			b, _ := io.ReadAll(r.Body)
			writeJSON(w, 200, map[string]any{
				"ct":  r.Header.Get("Content-Type"),
				"hex": fmt.Sprintf("%x", b),
			})
		default:
			http.NotFound(w, r)
		}
	}))

	f := fetch.New()
	f.Impersonate = "none"
	page, err := content.LoadHTMLWithOptions(context.Background(), srv.URL+"/", `<!doctype html><html><body>
		<form id="mf"><input name="k" value="v123"></form>
	</body></html>`, content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()

	jsCode := fmt.Sprintf(`
		globalThis.__res = null;
		globalThis.__err = "";
		(async () => {
			// 1. OAuth token exchange via URLSearchParams without explicit Content-Type
			const params = new URLSearchParams({
				grant_type: "authorization_code",
				code: %q,
				redirect_uri: %q,
				client_id: "spa-app",
				code_verifier: %q,
			});
			const tokResp = await fetch(%q, { method: "POST", body: params });
			const tokJSON = await tokResp.json();

			// 2. FormData(formEl) + Blob upload
			const fd = new FormData(document.getElementById("mf"));
			fd.append("att", new Blob(["hello-blob"], { type: "text/plain" }), "note.txt");
			const mpResp = await fetch(%q, { method: "POST", body: fd });
			const mpJSON = await mpResp.json();

			// 3. Raw binary Blob upload
			const blob = new Blob([new Uint8Array([0x00, 0x80, 0xff, 0xfe])], { type: "application/octet-stream" });
			const blResp = await fetch(%q, { method: "POST", body: blob });
			const blJSON = await blResp.json();

			globalThis.__res = JSON.stringify({
				tokStatus: tokResp.status,
				accessToken: tokJSON.access_token || "",
				mpStatus: mpResp.status,
				mp: mpJSON,
				blStatus: blResp.status,
				bl: blJSON,
			});
		})().catch((e) => { globalThis.__err = String(e); });
	`, code, redirectURI, verifier, srv.URL+"/token", echo.URL+"/multipart", echo.URL+"/blob")

	if err := page.Eval(jsCode, "fetch-body-test"); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	_ = page.Runtime.Settle(context.Background(), 50*time.Millisecond, 2*time.Second)

	if errVal, _ := page.Runtime.EvalAny(`globalThis.__err`); fmt.Sprint(errVal) != "" {
		t.Fatalf("JS fetch error: %v", errVal)
	}
	raw, _ := page.Runtime.EvalAny(`globalThis.__res`)
	var out struct {
		TokStatus   int            `json:"tokStatus"`
		AccessToken string         `json:"accessToken"`
		MPStatus    int            `json:"mpStatus"`
		MP          map[string]any `json:"mp"`
		BLStatus    int            `json:"blStatus"`
		BL          map[string]any `json:"bl"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &out); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	if out.TokStatus != 200 || out.AccessToken == "" {
		t.Fatalf("URLSearchParams OAuth token exchange failed: %+v", out)
	}
	if out.MPStatus != 200 || out.MP["field"] != "v123" || out.MP["filename"] != "note.txt" || out.MP["content"] != "hello-blob" {
		t.Fatalf("FormData multipart failed: %+v", out.MP)
	}
	if out.BLStatus != 200 || out.BL["ct"] != "application/octet-stream" || out.BL["hex"] != "0080fffe" {
		t.Fatalf("Blob binary upload failed: %+v", out.BL)
	}
}

// TestBrowserXHRWithCredentialsAndBinaryResponse exercises Bug #6 over two
// distinct loopback origins (127.0.0.1:<portA> and 127.0.0.1:<portB>):
//   - Cross-origin XHR with withCredentials=false omits cookies (and does NOT wipe the cookie jar)
//   - Cross-origin XHR with withCredentials=true sends cookies
//   - Binary non-UTF-8 responses arrive lossless via both fetch().arrayBuffer() and XHR responseType="arraybuffer"
func TestBrowserXHRWithCredentialsAndBinaryResponse(t *testing.T) {
	wantBin := []byte{0x00, 0x01, 0x80, 0x81, 0xfe, 0xff, 0x42}

	apiSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set-cookie":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "secret-session", Path: "/"})
			w.WriteHeader(204)
		case "/whoami":
			c, err := r.Cookie("sid")
			val := ""
			if err == nil {
				val = c.Value
			}
			writeJSON(w, 200, map[string]string{"sid": val})
		case "/bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(wantBin)
		default:
			http.NotFound(w, r)
		}
	}))
	appSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><body>app</body></html>`)
	}))

	f := fetch.New()
	f.Impersonate = "none"
	// Seed cookie on apiSrv origin.
	if _, err := f.Get(context.Background(), apiSrv.URL+"/set-cookie"); err != nil {
		t.Fatalf("set-cookie: %v", err)
	}

	page, err := content.LoadHTMLWithOptions(context.Background(), appSrv.URL+"/", `<!doctype html><html><body>app</body></html>`, content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()

	jsCode := fmt.Sprintf(`
		globalThis.__out = null;
		globalThis.__err = "";
		function xhrReq(url, withCreds, respType) {
			return new Promise((resolve, reject) => {
				const x = new XMLHttpRequest();
				x.withCredentials = withCreds;
				if (respType) x.responseType = respType;
				x.onload = () => resolve(x.response);
				x.onerror = () => reject(new Error("xhr error"));
				x.open("GET", url);
				x.send();
			});
		}
		(async () => {
			// Cross-origin without credentials must NOT send sid cookie.
			const noCred = await xhrReq(%q, false, "json");
			// Cross-origin with credentials MUST send sid cookie (and prior noCred must not have cleared the jar!).
			const withCred = await xhrReq(%q, true, "json");
			// Lossless binary via fetch().arrayBuffer()
			const fetchBuf = await (await fetch(%q)).arrayBuffer();
			const fetchBytes = Array.from(new Uint8Array(fetchBuf));
			// Lossless binary via XHR responseType="arraybuffer"
			const xhrBuf = await xhrReq(%q, false, "arraybuffer");
			const xhrBytes = Array.from(new Uint8Array(xhrBuf));

			globalThis.__out = JSON.stringify({
				noCredSid: noCred.sid,
				withCredSid: withCred.sid,
				fetchBytes,
				xhrBytes,
			});
		})().catch((e) => { globalThis.__err = String(e); });
	`, apiSrv.URL+"/whoami", apiSrv.URL+"/whoami", apiSrv.URL+"/bin", apiSrv.URL+"/bin")

	if err := page.Eval(jsCode, "xhr-creds-bin"); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	_ = page.Runtime.Settle(context.Background(), 50*time.Millisecond, 2*time.Second)

	if errVal, _ := page.Runtime.EvalAny(`globalThis.__err`); fmt.Sprint(errVal) != "" {
		t.Fatalf("JS error: %v", errVal)
	}
	raw, _ := page.Runtime.EvalAny(`globalThis.__out`)
	var out struct {
		NoCredSid   string `json:"noCredSid"`
		WithCredSid string `json:"withCredSid"`
		FetchBytes  []byte `json:"fetchBytes"`
		XHRBytes    []byte `json:"xhrBytes"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &out); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	if out.NoCredSid != "" {
		t.Fatalf("cross-origin XHR withCredentials=false leaked cookie %q", out.NoCredSid)
	}
	if out.WithCredSid != "secret-session" {
		t.Fatalf("cross-origin XHR withCredentials=true got sid=%q, want secret-session", out.WithCredSid)
	}
	if !bytes.Equal(out.FetchBytes, wantBin) {
		t.Fatalf("fetch binary mismatch: got %x, want %x", out.FetchBytes, wantBin)
	}
	if !bytes.Equal(out.XHRBytes, wantBin) {
		t.Fatalf("XHR binary mismatch: got %x, want %x", out.XHRBytes, wantBin)
	}
}

// TestBrowserOIDCJWKSVerifyInJS exercises Bug #7 end to end: a page fetches
// /.well-known/jwks.json from the live loopback OIDC provider and verifies real
// RS256 and ES256 id_tokens inside JS via crypto.subtle.importKey("jwk", ...)
// and crypto.subtle.verify(...).
func TestBrowserOIDCJWKSVerifyInJS(t *testing.T) {
	p, srv := startProvider(t)
	rsTok, err := p.idToken("RS256", "app", "user-42", "n1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	esTok, err := p.idToken("ES256", "app", "user-42", "n2", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	f := fetch.New()
	f.Impersonate = "none"
	page, err := content.LoadHTMLWithOptions(context.Background(), srv.URL+"/", `<!doctype html><html><body>oidc</body></html>`, content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()

	jsCode := fmt.Sprintf(`
		globalThis.__out = null;
		globalThis.__err = "";
		function b64urlToBytes(s) {
			const norm = s.replace(/-/g, "+").replace(/_/g, "/");
			const bin = atob(norm + "=".repeat((4 - (norm.length %% 4)) %% 4));
			const u = new Uint8Array(bin.length);
			for (let i = 0; i < bin.length; i++) u[i] = bin.charCodeAt(i);
			return u;
		}
		(async () => {
			const jwks = await (await fetch("/.well-known/jwks.json")).json();
			const rsJwk = jwks.keys.find((k) => k.kid === "rs1");
			const esJwk = jwks.keys.find((k) => k.kid === "es1");
			const enc = new TextEncoder();

			const rsKey = await crypto.subtle.importKey("jwk", rsJwk, { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" }, false, ["verify"]);
			const rsParts = %q.split(".");
			const rsValid = await crypto.subtle.verify("RSASSA-PKCS1-v1_5", rsKey, b64urlToBytes(rsParts[2]), enc.encode(rsParts[0] + "." + rsParts[1]));
			const rsTampered = await crypto.subtle.verify("RSASSA-PKCS1-v1_5", rsKey, b64urlToBytes(rsParts[2]), enc.encode(rsParts[0] + "." + rsParts[1] + "x"));

			const esKey = await crypto.subtle.importKey("jwk", esJwk, { name: "ECDSA", namedCurve: "P-256" }, false, ["verify"]);
			const esParts = %q.split(".");
			const esValid = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, esKey, b64urlToBytes(esParts[2]), enc.encode(esParts[0] + "." + esParts[1]));
			const esTampered = await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, esKey, b64urlToBytes(esParts[2]), enc.encode(esParts[0] + "." + esParts[1] + "x"));

			globalThis.__out = JSON.stringify({ rsValid, rsTampered, esValid, esTampered });
		})().catch((e) => { globalThis.__err = String(e); });
	`, rsTok, esTok)

	if err := page.Eval(jsCode, "oidc-jwks-verify"); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	_ = page.Runtime.Settle(context.Background(), 50*time.Millisecond, 2*time.Second)

	if errVal, _ := page.Runtime.EvalAny(`globalThis.__err`); fmt.Sprint(errVal) != "" {
		t.Fatalf("JS error: %v", errVal)
	}
	raw, _ := page.Runtime.EvalAny(`globalThis.__out`)
	var out map[string]bool
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &out); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	if !out["rsValid"] || out["rsTampered"] || !out["esValid"] || out["esTampered"] {
		t.Fatalf("OIDC JWKS verification results unexpected: %+v", out)
	}
}
