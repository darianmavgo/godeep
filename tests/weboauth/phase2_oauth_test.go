package weboauth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// TestBrowserSessionStorageSurvivesCrossOriginOAuthRedirect exercises Bug #1:
// tab-scoped sessionStorage survives app -> IdP -> app cross-origin redirects
// across fresh Page/QuickJS VMs while staying strictly origin-isolated.
func TestBrowserSessionStorageSurvivesCrossOriginOAuthRedirect(t *testing.T) {
	appSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>app</body></html>`)
	}))
	idpSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>idp</body></html>`)
	}))

	f := fetch.New()
	f.Impersonate = "none"
	tabSession := map[string]map[string]string{}

	// 1. App stores PKCE code_verifier & oauth_state before redirecting to IdP.
	p1, err := content.LoadWithOptions(context.Background(), appSrv.URL+"/login", content.Options{
		Fetcher:        f,
		SessionStorage: tabSession,
		Settle:         50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load app /login: %v", err)
	}
	if err := p1.Eval(`
		sessionStorage.setItem("oauth_state", "st-123");
		sessionStorage.setItem("code_verifier", "ver-xyz-456");
	`, "set-session"); err != nil {
		t.Fatalf("p1 eval: %v", err)
	}
	_ = p1.Close() // destroys Page 1 and its QuickJS VM

	// 2. Cross-origin navigation to IdP must NOT see app's sessionStorage.
	p2, err := content.LoadWithOptions(context.Background(), idpSrv.URL+"/authorize", content.Options{
		Fetcher:        f,
		SessionStorage: tabSession,
		Settle:         50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load idp /authorize: %v", err)
	}
	if err := p2.Eval(`
		globalThis.__idpView = JSON.stringify({
			verifier: sessionStorage.getItem("code_verifier"),
			len: sessionStorage.length,
		});
		sessionStorage.setItem("idp_step", "consented");
	`, "idp-session"); err != nil {
		t.Fatalf("p2 eval: %v", err)
	}
	idpRaw, _ := p2.Runtime.EvalAny(`globalThis.__idpView`)
	var idpOut struct {
		Verifier *string `json:"verifier"`
		Len      int     `json:"len"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(idpRaw)), &idpOut); err != nil {
		t.Fatalf("unmarshal idp view %q: %v", idpRaw, err)
	}
	if idpOut.Verifier != nil || idpOut.Len != 0 {
		t.Fatalf("cross-origin IdP leaked app sessionStorage: %+v", idpOut)
	}
	_ = p2.Close()

	// 3. Callback back to app origin in a brand-new Page/QuickJS VM recovers both keys.
	p3, err := content.LoadWithOptions(context.Background(), appSrv.URL+"/callback?code=abc&state=st-123", content.Options{
		Fetcher:        f,
		SessionStorage: tabSession,
		Settle:         50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load app /callback: %v", err)
	}
	defer p3.Close()
	if err := p3.Eval(`
		globalThis.__cb = JSON.stringify({
			state: sessionStorage.getItem("oauth_state"),
			verifier: sessionStorage.getItem("code_verifier"),
			idpLeak: sessionStorage.getItem("idp_step"),
			len: sessionStorage.length,
			keys: Object.keys(sessionStorage).sort(),
		});
	`, "cb-session"); err != nil {
		t.Fatalf("p3 eval: %v", err)
	}
	cbRaw, _ := p3.Runtime.EvalAny(`globalThis.__cb`)
	var cbOut struct {
		State    string   `json:"state"`
		Verifier string   `json:"verifier"`
		IDPLeak  *string  `json:"idpLeak"`
		Len      int      `json:"len"`
		Keys     []string `json:"keys"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(cbRaw)), &cbOut); err != nil {
		t.Fatalf("unmarshal cb %q: %v", cbRaw, err)
	}
	if cbOut.State != "st-123" || cbOut.Verifier != "ver-xyz-456" || cbOut.IDPLeak != nil || cbOut.Len != 2 {
		t.Fatalf("app callback sessionStorage mismatch: %+v", cbOut)
	}
	if len(cbOut.Keys) != 2 || cbOut.Keys[0] != "code_verifier" || cbOut.Keys[1] != "oauth_state" {
		t.Fatalf("Object.keys(sessionStorage) = %v, want [code_verifier oauth_state]", cbOut.Keys)
	}
}

// TestBrowserLocalStorageEnumerationAfterRedirect exercises Bug #5:
// hydrating an origin's full localStorage map on EnsureJS() so length, key(i),
// and Object.keys(localStorage) work immediately on callback without prior getItem().
func TestBrowserLocalStorageEnumerationAfterRedirect(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)

	appSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/start":
			fmt.Fprint(w, `<!doctype html><html><body><script>
				localStorage.setItem("msal.tx1.request.params", '{"state":"s1"}');
				localStorage.setItem("@@auth0spajs@@::tx", '{"nonce":"n1"}');
			</script></body></html>`)
		case "/callback":
			// Immediately inspect length, key(i), Object.keys() before any getItem()!
			fmt.Fprint(w, `<!doctype html><html><body><script>
				const keysByIndex = [];
				for (let i = 0; i < localStorage.length; i++) keysByIndex.push(localStorage.key(i));
				globalThis.__ls = JSON.stringify({
					len: localStorage.length,
					keys: Object.keys(localStorage).sort(),
					keysByIndex: keysByIndex.sort(),
					isStorage: localStorage instanceof Storage,
					hasKey: "msal.tx1.request.params" in localStorage,
				});
			</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	idpSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><script>
			globalThis.__idpLS = JSON.stringify({ len: localStorage.length, keys: Object.keys(localStorage) });
		</script></body></html>`)
	}))

	f := fetch.New()
	f.Impersonate = "none"

	p1, err := content.LoadWithOptions(context.Background(), appSrv.URL+"/start", content.Options{
		Fetcher: f,
		Store:   st,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load /start: %v", err)
	}
	_ = p1.Close()

	// Cross-origin IdP must see empty localStorage.
	p2, err := content.LoadWithOptions(context.Background(), idpSrv.URL+"/login", content.Options{
		Fetcher: f,
		Store:   st,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load idp: %v", err)
	}
	idpRaw, _ := p2.Runtime.EvalAny(`globalThis.__idpLS`)
	_ = p2.Close()
	if fmt.Sprint(idpRaw) != `{"len":0,"keys":[]}` {
		t.Fatalf("cross-origin IdP saw non-empty localStorage: %v", idpRaw)
	}

	// Redirect back to app origin: full localStorage must be hydrated on EnsureJS().
	p3, err := content.LoadWithOptions(context.Background(), appSrv.URL+"/callback", content.Options{
		Fetcher: f,
		Store:   st,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load /callback: %v", err)
	}
	defer p3.Close()
	raw, _ := p3.Runtime.EvalAny(`globalThis.__ls`)
	var out struct {
		Len         int      `json:"len"`
		Keys        []string `json:"keys"`
		KeysByIndex []string `json:"keysByIndex"`
		IsStorage   bool     `json:"isStorage"`
		HasKey      bool     `json:"hasKey"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &out); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	want := []string{"@@auth0spajs@@::tx", "msal.tx1.request.params"}
	if out.Len != 2 || !out.IsStorage || !out.HasKey {
		t.Fatalf("localStorage enumeration failed: %+v", out)
	}
	if strings.Join(out.Keys, ",") != strings.Join(want, ",") || strings.Join(out.KeysByIndex, ",") != strings.Join(want, ",") {
		t.Fatalf("localStorage keys mismatch: keys=%v keysByIndex=%v want=%v", out.Keys, out.KeysByIndex, want)
	}
}

// TestBrowserCookieSameSiteAndFetchHeaders exercises Bug #9 over real loopback
// TLS servers (https://127.0.0.1:<portA> vs https://localhost:<portB>, which
// are cross-site and cross-origin):
//   - SameSite=None without Secure is rejected on storage
//   - Cross-site JS fetch() sends only SameSite=None; Secure (not Strict or Lax)
//   - Cross-site top-level GET nav sends Lax + None; Secure (not Strict)
//   - JS fetch() GET never carries Sec-Fetch-Mode: navigate / Sec-Fetch-Dest: document / Sec-Fetch-User: ?1 / Accept: text/html
//   - Cross-origin GET fetch() sends Origin and strips Referer to origin (strict-origin-when-cross-origin, never leaking ?code=...&state=...)
func TestBrowserCookieSameSiteAndFetchHeaders(t *testing.T) {
	inspectHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seed":
			http.SetCookie(w, &http.Cookie{Name: "c_strict", Value: "1", Path: "/", SameSite: http.SameSiteStrictMode})
			http.SetCookie(w, &http.Cookie{Name: "c_lax", Value: "2", Path: "/", SameSite: http.SameSiteLaxMode})
			http.SetCookie(w, &http.Cookie{Name: "c_none_sec", Value: "3", Path: "/", SameSite: http.SameSiteNoneMode, Secure: true})
			http.SetCookie(w, &http.Cookie{Name: "c_none_insec", Value: "4", Path: "/", SameSite: http.SameSiteNoneMode, Secure: false})
			w.WriteHeader(http.StatusNoContent)
		case "/inspect":
			cookies := map[string]string{}
			for _, c := range r.Cookies() {
				cookies[c.Name] = c.Value
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"cookies":        cookies,
				"origin":         r.Header.Get("Origin"),
				"referer":        r.Header.Get("Referer"),
				"accept":         r.Header.Get("Accept"),
				"sec_fetch_mode": r.Header.Get("Sec-Fetch-Mode"),
				"sec_fetch_dest": r.Header.Get("Sec-Fetch-Dest"),
				"sec_fetch_user": r.Header.Get("Sec-Fetch-User"),
				"sec_fetch_site": r.Header.Get("Sec-Fetch-Site"),
			})
		default:
			http.NotFound(w, r)
		}
	})

	apiSrv := serveTLS(t, inspectHandler)
	appSrv := serveTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/callback":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><body>cb</body></html>`)
		case "/same-api":
			writeJSON(w, http.StatusOK, map[string]any{
				"origin":         r.Header.Get("Origin"),
				"referer":        r.Header.Get("Referer"),
				"accept":         r.Header.Get("Accept"),
				"sec_fetch_mode": r.Header.Get("Sec-Fetch-Mode"),
				"sec_fetch_dest": r.Header.Get("Sec-Fetch-Dest"),
				"sec_fetch_user": r.Header.Get("Sec-Fetch-User"),
				"sec_fetch_site": r.Header.Get("Sec-Fetch-Site"),
			})
		default:
			http.NotFound(w, r)
		}
	}))

	// Use localhost for appSrv so its site ("localhost") differs from apiSrv ("127.0.0.1").
	appU, _ := url.Parse(appSrv.URL)
	appOrigin := "https://localhost:" + appU.Port()

	// Use default Chrome impersonation so we verify ImpersonateChrome() nav headers
	// are stripped from JS fetch() GET requests.
	f := fetch.New()
	f.Client.SetTLSClientConfig(&tls.Config{InsecureSkipVerify: true})

	// Seed cookies on apiSrv (https://127.0.0.1:<portA>).
	if _, err := f.Get(context.Background(), apiSrv.URL+"/seed"); err != nil {
		t.Fatalf("seed cookies: %v", err)
	}

	// 1. Same-site direct request to apiSrv sees strict, lax, none_sec — NEVER none_insec.
	sameRes, err := f.Get(context.Background(), apiSrv.URL+"/inspect")
	if err != nil {
		t.Fatalf("same-site inspect: %v", err)
	}
	var sameInfo struct {
		Cookies map[string]string `json:"cookies"`
	}
	if err := json.Unmarshal(sameRes.Body, &sameInfo); err != nil {
		t.Fatalf("unmarshal same-site: %v", err)
	}
	if sameInfo.Cookies["c_strict"] != "1" || sameInfo.Cookies["c_lax"] != "2" || sameInfo.Cookies["c_none_sec"] != "3" {
		t.Fatalf("same-site cookies missing expected entries: %+v", sameInfo.Cookies)
	}
	if _, ok := sameInfo.Cookies["c_none_insec"]; ok {
		t.Fatalf("SameSite=None without Secure should have been rejected on storage: %+v", sameInfo.Cookies)
	}

	// 2. Cross-site top-level GET navigation sends lax + none_sec, NOT strict.
	navRes, err := f.Do(context.Background(), fetch.Request{
		Method:          http.MethodGet,
		URL:             apiSrv.URL + "/inspect",
		InitiatorOrigin: appOrigin,
		Mode:            "navigate",
		Dest:            "document",
	})
	if err != nil {
		t.Fatalf("cross-site top-level nav: %v", err)
	}
	var navInfo struct {
		Cookies map[string]string `json:"cookies"`
	}
	if err := json.Unmarshal(navRes.Body, &navInfo); err != nil {
		t.Fatalf("unmarshal nav: %v", err)
	}
	if navInfo.Cookies["c_lax"] != "2" || navInfo.Cookies["c_none_sec"] != "3" || navInfo.Cookies["c_strict"] != "" {
		t.Fatalf("cross-site top-level nav cookies = %+v, want {c_lax:2 c_none_sec:3}", navInfo.Cookies)
	}

	// 3. Load app page at https://localhost:<portB>/callback?code=SECRET_CODE&state=SECRET_STATE
	// and perform both cross-site GET fetch() and same-origin GET fetch().
	cbURL := appOrigin + "/callback?code=SECRET_CODE&state=SECRET_STATE"
	page, err := content.LoadHTMLWithOptions(context.Background(), cbURL, `<!doctype html><html><body>cb</body></html>`, content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load cb page: %v", err)
	}
	defer page.Close()

	jsCode := fmt.Sprintf(`
		globalThis.__out = null;
		globalThis.__err = "";
		(async () => {
			const cross = await (await fetch(%q, { credentials: "include" })).json();
			const same = await (await fetch("/same-api")).json();
			globalThis.__out = JSON.stringify({ cross, same });
		})().catch((e) => { globalThis.__err = String(e); });
	`, apiSrv.URL+"/inspect")
	if err := page.Eval(jsCode, "fetch-headers-test"); err != nil {
		t.Fatalf("Eval: %v", err)
	}
	_ = page.Runtime.Settle(context.Background(), 50*time.Millisecond, 2*time.Second)
	if errVal, _ := page.Runtime.EvalAny(`globalThis.__err`); fmt.Sprint(errVal) != "" {
		t.Fatalf("JS fetch error: %v", errVal)
	}
	raw, _ := page.Runtime.EvalAny(`globalThis.__out`)
	var out struct {
		Cross struct {
			Cookies      map[string]string `json:"cookies"`
			Origin       string            `json:"origin"`
			Referer      string            `json:"referer"`
			Accept       string            `json:"accept"`
			SecFetchMode string            `json:"sec_fetch_mode"`
			SecFetchDest string            `json:"sec_fetch_dest"`
			SecFetchUser string            `json:"sec_fetch_user"`
			SecFetchSite string            `json:"sec_fetch_site"`
		} `json:"cross"`
		Same struct {
			Origin       string `json:"origin"`
			Referer      string `json:"referer"`
			Accept       string `json:"accept"`
			SecFetchMode string `json:"sec_fetch_mode"`
			SecFetchDest string `json:"sec_fetch_dest"`
			SecFetchUser string `json:"sec_fetch_user"`
			SecFetchSite string `json:"sec_fetch_site"`
		} `json:"same"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &out); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}

	// Cross-site fetch assertions:
	if len(out.Cross.Cookies) != 1 || out.Cross.Cookies["c_none_sec"] != "3" {
		t.Fatalf("cross-site fetch cookies = %+v, want only c_none_sec=3", out.Cross.Cookies)
	}
	if out.Cross.Origin != appOrigin {
		t.Fatalf("cross-origin GET fetch Origin = %q, want %q", out.Cross.Origin, appOrigin)
	}
	if out.Cross.Referer != appOrigin+"/" || strings.Contains(out.Cross.Referer, "SECRET_CODE") || strings.Contains(out.Cross.Referer, "SECRET_STATE") {
		t.Fatalf("cross-origin Referer = %q, want %q (must strip OAuth query params)", out.Cross.Referer, appOrigin+"/")
	}
	if out.Cross.SecFetchMode != "cors" || out.Cross.SecFetchDest != "empty" || out.Cross.SecFetchUser != "" || out.Cross.SecFetchSite != "cross-site" {
		t.Fatalf("cross-site JS fetch Sec-Fetch-* wrong: %+v", out.Cross)
	}
	if strings.HasPrefix(out.Cross.Accept, "text/html") {
		t.Fatalf("JS fetch GET stamped HTML navigate Accept header: %q", out.Cross.Accept)
	}

	// Same-origin fetch assertions:
	if out.Same.SecFetchMode != "cors" || out.Same.SecFetchDest != "empty" || out.Same.SecFetchUser != "" || out.Same.SecFetchSite != "same-origin" {
		t.Fatalf("same-origin JS fetch Sec-Fetch-* wrong: %+v", out.Same)
	}
	if out.Same.Referer != cbURL {
		t.Fatalf("same-origin Referer = %q, want %q", out.Same.Referer, cbURL)
	}
}

// TestBrowserURLSearchLocationHashAndReplace exercises Bug #10:
//   - url.search <-> url.searchParams bidirectional synchronization
//   - location.hash assignment fires hashchange event with oldURL/newURL and updates Go page URL
//   - location.replace() does not push a duplicate history entry and marks PendingNavReplace
func TestBrowserURLSearchLocationHashAndReplace(t *testing.T) {
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>app</body></html>`)
	}))
	f := fetch.New()
	f.Impersonate = "none"

	page, err := content.LoadWithOptions(context.Background(), srv.URL+"/auth", content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	defer page.Close()

	if err := page.Eval(`
		// 1. url.search <-> url.searchParams sync
		const u = new URL("https://app.example/cb?old=1");
		const sp = u.searchParams;
		u.search = "?code=abc&state=xyz";
		const afterSearchSet = {
			hasOld: sp.has("old"),
			code: sp.get("code"),
			state: sp.get("state"),
			href: u.href,
		};
		sp.set("extra", "42");
		const afterParamsSet = u.search;

		// 2. location.hash fires hashchange
		let hc = null;
		window.addEventListener("hashchange", (ev) => {
			hc = { oldURL: ev.oldURL, newURL: ev.newURL };
		});
		location.hash = "#access_token=tok99&token_type=bearer";

		// 3. location.replace() does NOT push a duplicate history entry
		const lenBeforeReplace = history.length;
		location.replace("/done");
		const lenAfterReplace = history.length;

		globalThis.__res = JSON.stringify({
			afterSearchSet,
			afterParamsSet,
			hc,
			lenBeforeReplace,
			lenAfterReplace,
		});
	`, "url-location-test"); err != nil {
		t.Fatalf("Eval: %v", err)
	}

	raw, _ := page.Runtime.EvalAny(`globalThis.__res`)
	var out struct {
		AfterSearchSet struct {
			HasOld bool   `json:"hasOld"`
			Code   string `json:"code"`
			State  string `json:"state"`
			Href   string `json:"href"`
		} `json:"afterSearchSet"`
		AfterParamsSet   string `json:"afterParamsSet"`
		HC               *struct {
			OldURL string `json:"oldURL"`
			NewURL string `json:"newURL"`
		} `json:"hc"`
		LenBeforeReplace int `json:"lenBeforeReplace"`
		LenAfterReplace  int `json:"lenAfterReplace"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &out); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}

	if out.AfterSearchSet.HasOld || out.AfterSearchSet.Code != "abc" || out.AfterSearchSet.State != "xyz" {
		t.Fatalf("url.search -> searchParams sync failed: %+v", out.AfterSearchSet)
	}
	if out.AfterParamsSet != "?code=abc&state=xyz&extra=42" {
		t.Fatalf("searchParams -> url.search sync failed: %q", out.AfterParamsSet)
	}
	if out.HC == nil || !strings.HasSuffix(out.HC.OldURL, "/auth") || !strings.HasSuffix(out.HC.NewURL, "/auth#access_token=tok99&token_type=bearer") {
		t.Fatalf("hashchange event mismatch: %+v", out.HC)
	}
	if !strings.HasSuffix(page.URL, "/auth#access_token=tok99&token_type=bearer") {
		t.Fatalf("Go page.URL not updated by location.hash: %q", page.URL)
	}
	if out.LenAfterReplace != out.LenBeforeReplace {
		t.Fatalf("location.replace pushed duplicate history entry: before=%d after=%d", out.LenBeforeReplace, out.LenAfterReplace)
	}
	if page.PendingNav != srv.URL+"/done" || !page.PendingNavReplace {
		t.Fatalf("location.replace PendingNav=%q PendingNavReplace=%v, want %q true", page.PendingNav, page.PendingNavReplace, srv.URL+"/done")
	}
}

// TestBrowserBroadcastChannelAndWindowOpenPopup exercises Bug #3 over real
// loopback servers:
//   - Same-origin BroadcastChannel delivers across Pages in a BroadcastBus (and blocks cross-origin)
//   - window.open() returns a non-null WindowProxy even without a host callback (no TypeError)
//   - Wired OnWindowOpen / PopupHandle / OpenerPostMessage / OnWindowClose completes a full popup OAuth handshake
func TestBrowserBroadcastChannelAndWindowOpenPopup(t *testing.T) {
	appSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>app</body></html>`)
	}))
	otherSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>other</body></html>`)
	}))

	f := fetch.New()
	f.Impersonate = "none"
	bus := content.NewBroadcastBus()

	// 1. Same-origin BroadcastChannel across two app Pages, isolated from otherSrv.
	appA, err := content.LoadWithOptions(context.Background(), appSrv.URL+"/main", content.Options{
		Fetcher:   f,
		Broadcast: bus,
		Settle:    50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load appA: %v", err)
	}
	defer appA.Close()

	appB, err := content.LoadWithOptions(context.Background(), appSrv.URL+"/cb", content.Options{
		Fetcher:   f,
		Broadcast: bus,
		Settle:    50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load appB: %v", err)
	}
	defer appB.Close()

	otherPage, err := content.LoadWithOptions(context.Background(), otherSrv.URL+"/", content.Options{
		Fetcher:   f,
		Broadcast: bus,
		Settle:    50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("load otherPage: %v", err)
	}
	defer otherPage.Close()

	if err := appA.Eval(`
		globalThis.__bcGot = null;
		const ch = new BroadcastChannel("oauth");
		ch.onmessage = (ev) => { globalThis.__bcGot = JSON.stringify({ data: ev.data, origin: ev.origin }); };
	`, "bc-listen-a"); err != nil {
		t.Fatalf("appA eval: %v", err)
	}
	if err := otherPage.Eval(`
		globalThis.__bcGot = null;
		const ch = new BroadcastChannel("oauth");
		ch.onmessage = (ev) => { globalThis.__bcGot = JSON.stringify(ev.data); };
	`, "bc-listen-other"); err != nil {
		t.Fatalf("otherPage eval: %v", err)
	}
	if err := appB.Eval(`
		const ch = new BroadcastChannel("oauth");
		ch.postMessage({ type: "oauth_done", code: "bc-99" });
	`, "bc-post-b"); err != nil {
		t.Fatalf("appB eval: %v", err)
	}

	_ = appA.Runtime.Settle(context.Background(), 50*time.Millisecond, 500*time.Millisecond)
	_ = otherPage.Runtime.Settle(context.Background(), 50*time.Millisecond, 500*time.Millisecond)

	bcRaw, _ := appA.Runtime.EvalAny(`globalThis.__bcGot`)
	var bcOut struct {
		Data   map[string]string `json:"data"`
		Origin string            `json:"origin"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(bcRaw)), &bcOut); err != nil {
		t.Fatalf("appA did not receive BroadcastChannel message (%q): %v", bcRaw, err)
	}
	if bcOut.Data["code"] != "bc-99" || bcOut.Origin != appSrv.URL {
		t.Fatalf("unexpected BroadcastChannel payload: %+v", bcOut)
	}
	if otherGot, _ := otherPage.Runtime.EvalAny(`globalThis.__bcGot`); otherGot != nil {
		t.Fatalf("cross-origin page received BroadcastChannel message: %v", otherGot)
	}

	// 2. Standalone window.open() without host callback returns non-null WindowProxy (no TypeError).
	if err := otherPage.Eval(`
		const p = window.open("/popup", "p", "width=400,height=500");
		p.focus();
		p.postMessage({ ping: 1 }, "*");
		const before = p.closed;
		p.close();
		globalThis.__stub = JSON.stringify({ nonNull: p !== null, before, after: p.closed });
	`, "window-open-stub"); err != nil {
		t.Fatalf("window.open stub threw: %v", err)
	}
	stubRaw, _ := otherPage.Runtime.EvalAny(`globalThis.__stub`)
	if fmt.Sprint(stubRaw) != `{"nonNull":true,"before":false,"after":true}` {
		t.Fatalf("window.open stub unexpected result: %v", stubRaw)
	}

	// 3. Full two-way popup OAuth flow via OnWindowOpen / PopupHandle / OpenerPostMessage / OnWindowClose.
	var mu sync.Mutex
	var popupPage *content.Page
	var popupClosed bool
	var openerPage *content.Page

	openerPage, err = content.LoadWithOptions(context.Background(), appSrv.URL+"/signin", content.Options{
		Fetcher: f,
		Settle:  50 * time.Millisecond,
		OnWindowOpen: func(rawURL, target, features string) *content.PopupHandle {
			pp, perr := content.LoadWithOptions(context.Background(), rawURL, content.Options{
				Fetcher: f,
				Settle:  50 * time.Millisecond,
				OpenerPostMessage: func(dataJSON, targetOrigin string) {
					openerPage.DeliverMessage(dataJSON, otherSrv.URL)
				},
				OnWindowClose: func() {
					mu.Lock()
					popupClosed = true
					mu.Unlock()
				},
			})
			if perr != nil {
				t.Errorf("open popup %s: %v", rawURL, perr)
				return nil
			}
			_ = pp.Eval(`
				window.addEventListener("message", (ev) => {
					if (ev.data && ev.data.req === "auth") {
						window.opener.postMessage({ code: "popup-code-77", state: ev.data.state }, "*");
						window.close();
					}
				});
			`, "popup-handler")
			mu.Lock()
			popupPage = pp
			mu.Unlock()
			return &content.PopupHandle{
				PostMessage: func(dataJSON, targetOrigin string) {
					pp.DeliverMessage(dataJSON, appSrv.URL)
				},
				Close: func() {
					mu.Lock()
					popupClosed = true
					mu.Unlock()
				},
				IsClosed: func() bool {
					mu.Lock()
					defer mu.Unlock()
					return popupClosed
				},
			}
		},
	})
	if err != nil {
		t.Fatalf("load openerPage: %v", err)
	}
	defer openerPage.Close()
	defer func() {
		mu.Lock()
		pp := popupPage
		mu.Unlock()
		if pp != nil {
			_ = pp.Close()
		}
	}()

	if err := openerPage.Eval(fmt.Sprintf(`
		globalThis.__popupMsg = null;
		window.addEventListener("message", (ev) => {
			globalThis.__popupMsg = JSON.stringify({ data: ev.data, origin: ev.origin });
		});
		globalThis.__pop = window.open(%q, "oauth_popup", "width=500,height=600");
		globalThis.__pop.focus();
		globalThis.__pop.postMessage({ req: "auth", state: "st-77" }, "*");
	`, otherSrv.URL+"/oauth-popup"), "opener-flow"); err != nil {
		t.Fatalf("opener eval: %v", err)
	}

	mu.Lock()
	pp := popupPage
	mu.Unlock()
	if pp == nil {
		t.Fatalf("OnWindowOpen was not invoked")
	}
	_ = pp.Runtime.Settle(context.Background(), 50*time.Millisecond, 500*time.Millisecond)
	_ = openerPage.Runtime.Settle(context.Background(), 50*time.Millisecond, 500*time.Millisecond)

	msgRaw, _ := openerPage.Runtime.EvalAny(`globalThis.__popupMsg`)
	var msgOut struct {
		Data   map[string]string `json:"data"`
		Origin string            `json:"origin"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(msgRaw)), &msgOut); err != nil {
		t.Fatalf("opener did not receive popup postMessage (%q): %v", msgRaw, err)
	}
	if msgOut.Data["code"] != "popup-code-77" || msgOut.Data["state"] != "st-77" || msgOut.Origin != otherSrv.URL {
		t.Fatalf("unexpected popup postMessage: %+v", msgOut)
	}
	closedVal, _ := openerPage.Runtime.EvalAny(`globalThis.__pop.closed`)
	if closedVal != true {
		t.Fatalf("expected popup.closed === true after window.close(), got %v", closedVal)
	}
}
