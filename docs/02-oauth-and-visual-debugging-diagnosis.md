# Root-Cause Diagnosis: Why OAuth Fails and Why Visual Debugging Is Endless

Two pain points stand out in [`chromiumgo`](../chromiumgo) today:
1. **"Total failure on 10-year-old tech like OAuth"** despite passing unit tests and loading Google Sign-In's initial identifier screen (`cmd/authprobe`).
2. **"An insane amount of debugging visual problems"** where fixing one site (`google.com`, Workspace nav, YouTube masthead) immediately reveals broken layout, blank icons, or overflowing cards on the next site.

Below is the exact code-level audit of **why both happen**, why several fixes **already exist in [`godeep`](../godeep)**, and how changing the debugging methodology eliminates visual whack-a-mole.

---

## Part 1: The 11 Concrete Bugs Breaking OAuth & Modern Auth in `chromiumgo`

OAuth 2.0 (RFC 6749, 2012), OpenID Connect (2014), and PKCE (RFC 7636, 2015) look simple on paper (a redirect and a `POST /token`), yet in real browsers they exercise **cross-navigation tab storage, programmatic form submission, popup/opener windows, cookie `SameSite` across 302 chains, `application/x-www-form-urlencoded` fetch semantics, asymmetric JWK WebCrypto, persistent iframes, and TLS/UA consistency**. Every single one of those links currently has a deterministic break in `chromiumgo`:

### 1. `sessionStorage` Is Wiped on Every Redirect (Kills Nearly Every OAuth2 + PKCE Flow)
- **Where:** `chromiumgo/v8/js/prelude/30_bom.js:573-610`, `chromiumgo/browser/session.go:559-610`
- **What happens:** `localStorage` calls `host("storageSet", k, v)` to persist in SQLite, whereas `sessionStorage` (`makeStorage("session")`) writes **only to an in-memory `new Map()` inside the current `content.Page`'s QuickJS VM**. When the user clicks "Sign In", the app navigates (`app.com` → `idp.com/authorize` → `app.com/callback?code=...&state=...`). Each navigation creates a fresh `content.Page` and destroys the previous QuickJS VM—**erasing `sessionStorage`**.
- **Why OAuth fails:** Virtually every standard OAuth/OIDC SDK written in the last decade (`oidc-client-ts`, Auth0 SPA SDK, NextAuth/Auth.js, Okta Auth JS, MSAL.js, Clerk, Supabase, Firebase redirect) stores `oauth_state`, `nonce`, and PKCE `code_verifier` in **`sessionStorage`** (tab-scoped per HTML5 spec: survives top-level navigations within the same tab, isolated per origin). On callback, `sessionStorage.getItem("code_verifier")` returns `null`, aborting login with `Invalid state` or `Missing PKCE verifier`.
- **Fix:** Store `sessionStorage` in Go on the **`browser.Tab`** struct (`map[origin]map[key]value`), surviving cross-origin navigations within that tab and cleared only when the tab closes.

### 2. Programmatic `form.submit()`, `form.requestSubmit()`, and `el.click()` Are Silent No-Ops
- **Where:** `chromiumgo/v8/js/prelude/20_dom.js:796-800, 1070`
- **What happens:**
  - `HTMLFormElement.prototype.submit` (`20_dom.js:1070`) is literally `submit() {}`—an empty function!
  - `HTMLFormElement.prototype.requestSubmit` (`20_dom.js:1071-1075`) dispatches a synthetic JS `SubmitEvent` on the DOM node without triggering native HTTP form submission.
  - `HTMLElement.prototype.click()` (`20_dom.js:796-800`) checks `if (!ev.defaultPrevented && g.__activate) g.__activate(this)`—and **`g.__activate` is never defined anywhere in the codebase**.
- **Why OAuth fails:** Enterprise SSO, SAML 2.0 HTTP-POST bindings, OAuth/OIDC `response_mode=form_post`, Google/Microsoft/Okta intermediate redirect bridges (`<body onload="document.forms[0].submit()">`), and JS login buttons that call `hiddenForm.submit()` or `anchor.click()` after pre-flight validation silently freeze on a blank interstitial page.
- **Fix:** Route `HTMLFormElement.prototype.submit` (bypassing `submit` event listeners per spec), `requestSubmit`, and default `g.__activate` on `<a href>`, `<button type="submit">`, and `<input type="submit|checkbox|radio">` to a host `"submitForm"` / `"activateNode"` bridge in `content/js.go` → `browser.Session` (honoring `formaction`, `formmethod`, and `enctype`).

### 3. `window.open()` Is Hardcoded to Return `null` (Kills All Popup OAuth Flows)
- **Where:** `chromiumgo/v8/js/prelude/30_bom.js:1552` (`define(g, "open", () => null);`)
- **What happens:** Any "Sign in with Google / GitHub / Apple / Microsoft" button using popup flows (`google.accounts.oauth2.initCodeClient`, Firebase `signInWithPopup`, MSAL `loginPopup`, Auth0 `loginWithPopup`, OAuth 1.0a/2.0 popups) calls `const popup = window.open(authUrl, name, features)`, gets `null`, and immediately throws `Popup blocked` or `TypeError: Cannot read properties of null (reading 'focus')`.
- **Fix:** Open a child tab in `browser.Session` retaining an `openerTabID` handle, expose a cross-tab `WindowProxy` stub supporting `opener.postMessage(msg, targetOrigin)`, `popup.closed`, and `window.close()` (closing the child tab and returning focus to `openerTabID`), and implement `BroadcastChannel` (`30_bom.js:1068`, currently a no-op) across tabs in the same `Session` so multi-tab OAuth callback broadcasters work.

### 4. `fetch()` Drops `Content-Type` on `URLSearchParams` & Sends `"[object FormData]"`
- **Where:** `chromiumgo/v8/js/prelude/30_bom.js:644, 680-697, 786-798`
- **What happens:** In RFC 6749 §4.1.3, the OAuth token exchange (`POST /oauth/token`) MUST be encoded as `application/x-www-form-urlencoded`. JS apps write:
  ```js
  fetch("https://idp.example.com/oauth/token", {
    method: "POST",
    body: new URLSearchParams({ grant_type: "authorization_code", code, code_verifier, redirect_uri, client_id })
  })
  ```
  In `30_bom.js`, `Request` converts `req._body` via `String(req._body)` **without setting `Content-Type: application/x-www-form-urlencoded;charset=UTF-8`** (required by the WHATWG Fetch body-extraction table). Worse, if `body` is `FormData` or `Blob`, `String(req._body)` transmits the literal ASCII bytes `"[object FormData]"` / `"[object Blob]"`, and `new FormData(formEl)` ignores `formEl`.
- **Why OAuth fails:** Strict OAuth token endpoints (Okta, Keycloak, GitHub, Google, Auth0, Spring Authorization Server) see `POST /oauth/token` with missing `Content-Type` and reject the token exchange with `400 invalid_request`.

### 5. `localStorage` Enumeration (`length`, `key(i)`, `Object.keys`) Is Empty After Redirect
- **Where:** `chromiumgo/v8/js/prelude/30_bom.js:573-608`
- **What happens:** `makeStorage("local")` starts with an empty JS `Map` on each page load and only queries SQLite lazily inside `getItem(k)`. Thus after an OAuth redirect back to the app, `localStorage.length === 0`, `localStorage.key(0) === null`, and `Object.keys(localStorage)` is `[]`.
- **Why OAuth fails:** SDKs like MSAL.js, AWS Amplify/Cognito, and Auth0 scan `Object.keys(localStorage)` for dynamic transaction keys (`msal.<guid>.request.params`, `@@auth0spajs@@::...`) on callback and conclude no login was in progress.
- **Fix:** Hydrate the origin's full `StorageList` map on `EnsureJS()` (or back `length`/`key(i)`/`ownKeys` proxy trap directly from Go).

### 6. `XMLHttpRequest.withCredentials` Ignored & Binary Auth RPCs Corrupted via UTF-8
- **Where:** `chromiumgo/v8/js/prelude/30_bom.js:758, 832`, `chromiumgo/content/js.go:1251-1258, 1322`
- **What happens:**
  1. `XMLHttpRequest.prototype.send` (`30_bom.js:832`) calls `fetch(this._url, { method: this._method, headers: this._headers, body })` **without forwarding `credentials: this.withCredentials ? "include" : "same-origin"`**. Cross-origin SSO session-check XHRs with `xhr.withCredentials = true` have all cookies stripped (`omitCreds = true`).
  2. `content/js.go:1322` passes `string(res.Body)` into QuickJS and `Response.prototype.arrayBuffer()` re-encodes UTF-8 (`TextEncoder`), corrupting non-UTF-8 bytes (`0x80..0xFF` → `0xEF 0xBF 0xBD`) in binary protobuf / WebAuthn / gRPC-Web auth payloads.

### 7. `crypto.subtle` Only Supports Symmetric HMAC & AES-GCM (Fails OIDC JWT Verification & DPoP)
- **Where:** `chromiumgo/v8/js/crypto.go:22-124`, `chromiumgo/v8/js/prelude/30_bom.js:303-371`
- **What happens:** `importKey("jwk", ...)` only looks for symmetric `keyData.k` (`oct`), ignoring RSA (`n`, `e`) and EC (`crv`, `x`, `y`), and `crypto.subtle.verify()` unconditionally computes **HMAC** with an empty `_raw` buffer!
- **Why OAuth/OIDC fails:** Any OIDC client verifying an `id_token` JWT signature against `/.well-known/jwks.json` (`RS256`, `PS256`, `ES256`) or signing an OAuth 2.0 DPoP proof (`ES256`) gets `false` or an error. Go's standard library (`crypto/rsa`, `crypto/ecdsa`, `crypto/ed25519`, `crypto/elliptic`, `crypto/x509`, `golang.org/x/crypto/hkdf`, `pbkdf2`) already implements every one of these in pure Go (`CGO_ENABLED=0`) and just needs ~200 LOC in `v8/js/crypto.go`.

### 8. Static `<iframe>` Skipped, Dynamic Iframes Killed After 150 ms, Parent→Child `postMessage` Dead
- **Where:** `chromiumgo/content/render.go:278-302`, `chromiumgo/content/js.go:1626-1746`, `chromiumgo/v8/js/prelude/20_dom.js:955-961`
- **What happens:** Static `<iframe src="...">` elements in initial HTML are skipped by `render.go`; dynamic iframes run for 150 ms and immediately `subPage.Close()` (`js.go:1738`); and `iframe.contentWindow.postMessage(...)` dispatches onto a detached dummy `EventTarget` in the parent VM that never reaches the child VM.
- **Why OAuth fails:** OIDC Session Management (`check_session_iframe`), silent token renewal (`prompt=none` hidden iframe), Google Identity Services (`accounts.google.com/gsi/iframe`), and enterprise 2FA frames (Duo, 3DS) never complete two-way `postMessage` handshakes.

### 9. Cookie `SameSite` Unenforced, Unpartitioned GET Cache, and Wrong `Sec-Fetch-*` / `Origin` Headers
- **Where:** `chromiumgo/net/fetch/cookies.go:279-333`, `chromiumgo/net/fetch/fetch.go:177-179, 255-309`, `chromiumgo/content/js.go:1243-1250`
- **What happens:**
  - `SameSite` is stored in SQLite (`cookies.go:396`) and **never checked in `matchingLocked`**, nor is `SameSite=None` without `Secure` rejected.
  - Any `fetch(url)` `GET` with empty headers falls through `Fetcher.Do` → `Fetcher.Get` (`fetch.go:177-179`), stamping **top-level document navigation headers** (`Sec-Fetch-Mode: navigate`, `Sec-Fetch-Dest: document`, `Sec-Fetch-User: ?1`, `Accept: text/html,...`) onto JSON XHR/fetch calls and caching authenticated JSON responses in SQLite keyed only by URL!
  - Cross-origin `GET` `fetch()` omits the `Origin` header (`content/js.go:1247`), so CORS servers omit `Access-Control-Allow-Origin`, and `Referer` leaks full OAuth `?code=...&state=...` query strings cross-origin instead of `strict-origin-when-cross-origin`.

### 10. URL & History State Bugs (`url.search`, `location.hash`, `location.replace`, `pushState`)
- **Where:** `chromiumgo/v8/js/prelude/30_bom.js:136-219`, `chromiumgo/content/js.go:1584-1606`
- **What happens:** Assigning `u.search = "?..."` on `new URL(...)` fails to re-sync `u.searchParams`; assigning `location.hash` fails to fire `hashchange` or update Go (breaking OAuth Implicit `#access_token=...` callbacks); `location.replace()` pushes duplicate history entries (breaking Back button loops on OAuth redirects); and `history.back()` triggers a full network reload instead of `PopStateEvent`.

### 11. Impossible TLS + User-Agent + Client-Hints Fingerprint *(Already Solved in `godeep`!)*
- **Where:** `chromiumgo/net/fetch/fetch.go:71-86`, `chromiumgo/cmd/chromiumgo-engine/main.go:73`, `chromiumgo/v8/js/prelude/30_bom.js:505-527` vs **`godeep/apps/gomium/req.go:65-103`**
- **What happens:** `chromiumgo-engine` sends a **macOS Safari 18** HTTP `User-Agent` over Go stdlib `crypto/tls` (Go JA3/JA4 TLS & Go HTTP/2 SETTINGS fingerprint, no Brotli `br`), while JS `navigator` claims `vendor: "Google Inc."`, `brands: ["Chromium 131", "Google Chrome 131"]`, `architecture: "x86"` on an ARM64 M1 Mac, and sends zero `Sec-CH-UA` HTTP headers! Auth providers' risk engines (Google BotGuard, Okta ThreatInsight, Auth0 Attack Protection, Cloudflare) immediately flag this contradictory fingerprint.
- **How merging fixes it immediately:** `godeep/apps/gomium/req.go` **already wraps `github.com/imroc/req/v3` + `refraction-networking/utls` + `andybalholm/brotli` + `quic-go`** with `c.ImpersonateChrome()` / `ImpersonateSafari()` matching TLS cipher suites, ALPN, HTTP/2 frame settings, Brotli compression, and `Sec-CH-UA` headers—while dialing over `godeep`'s `cap.Net`!

---

## Part 2: The 8 Root Causes of Endless Visual Debugging

Visual debugging feels infinite in `chromiumgo` for two reasons: **(A) systemic CSS/layout shortcuts that cascade across thousands of sites**, and **(B) debugging visuals manually with screenshots instead of automated box-tree diffs against Chrome**.

### Systemic Rendering Bugs Multiplication Table

| # | Bug in `chromiumgo` | Exact Location | Visual Symptom Across the Web |
|---|---|---|---|
| **1** | **Eager `1280×800` evaluation of `calc()`, `clamp()`, `min()`, `max()`, `vw`, `vh` at CSS parse time** | `blink/css/value.go:31-51, 78-82` | `width: calc(100% - 32px)` inside a `360px` card evaluates against `percentBase = 1280px` → **`1248px` wide**, blowing out card layouts, login forms, and sidebars; `dvh`/`svh`/`vmin`/`vmax`/`ch` fail to parse. |
| **2** | **`@media` evaluated once at parse time against `1280×800` & `matchMedia` dark-mode mismatch** | `blink/css/parse.go:93-106, 195-211`; `30_bom.js:881-897` | Responsive breakpoints never adapt to actual window width; `matchMedia('(prefers-color-scheme: dark)')` always returns `false` even in Dark Mode. |
| **3** | **`inline`, `inline-block`, and `inline-flex` stripped of boxes while `<input>`/`<button>` force block rows** | `blink/layout/layout.go:2393-2412, 2610-2690` | Pill badges, nav chips, and OAuth buttons (`display: inline-flex`) lose all backgrounds, borders, padding, and flex alignment; sibling `<input>` + `<button>` search bars stack vertically instead of horizontally. |
| **4** | **`position: fixed` scrolls off-screen & `position: absolute` trapped by `position: static` parent** | `blink/layout/layout.go:333-336, 405-421, 743`; `blink/paint/paint.go:142-164` | Fixed top navbars, sticky headers, modals, and cookie banners scroll away with the document; dropdown menus/tooltips (`position: absolute`) anchor to the wrong parent box. |
| **5** | **`firstFamily()` drops CSS font fallback lists → 660-glyph `goregular` & tofu** | `blink/css/compute.go:1449-1458`; `skia/font.go:121-125` | `font-family: "Inter", sans-serif` keeps only `"inter"`, fails lookup, and falls back to embedded `goregular` instead of macOS/Win11 system sans-serif, with zero glyph fallback or emoji (whereas `godeep` already has `go-text/typesetting`, JetBrains Mono Nerd Font, and color `kernel/font/emoji.go`!). |
| **6** | **SVG `stroke` / `fill="none"` icons render 100% blank** | `skia/svg.go:258, 327` | Every stroke-based icon library (Lucide, Heroicons, Feather, Tabler: `<svg fill="none" stroke="currentColor">`), password-eye toggles, chevrons, and hamburger menus disappear completely. |
| **7** | **Modern CSS colors (`hsl`, `oklch`), `linear-gradient`, `box-shadow`, `:hover`/`:focus`, `::before`/`::after` missing** | `blink/css/color.go:63-90`; `selector.go:420`; `match.go:220` | Every Tailwind CSS v4 site (which emits `oklch(...)` colors by default) and `hsl()` design-system theme loses all background and text colors! |
| **8** | **Column flexbox ignores `flex-grow`/`flex-shrink` & JS `input.value` desyncs from Go layout** | `blink/layout/layout.go:671, 1609-1680`; `20_dom.js:1008` | Full-height `min-height: 100vh; flex-direction: column` app shells collapse `flex: 1` main content; JS-populated form inputs paint old/empty text. |

### Why Debugging Visuals Manually Doesn't Scale—and How `godeep` Already Solved the Analogous Problem
In `godeep`, debugging Apple Silicon RTKit firmware drivers (`smc`, `ans`, `dcp`, `agx`) by booting the Mac and staring at a black screen was equally painful—until `godeep` built **`tools/omarchy` + `tools/linuxref rtkitdiff`** (`godeep/docs/mac/DriverDevLoop.md`). Instead of guessing, `rtkitdiff` compares Asahi Linux's real hardware trace against `godeep`'s trace endpoint-by-endpoint and prints:
> *"ep 0x04: godeep stopped after 3 of Linux's 14 messages; last message was `IOReport 0x8 (the AP must echo it)`."*

`chromiumgo` already calls real local Google Chrome inside `cmd/chromiumgo-bench`, yet **never diffs Chrome's layout rectangles, computed styles, or network HAR traces against its own**! Adding a single `godev webref diff <url>` command (detailed in [`04-multi-agent-testing-workflow.md`](04-multi-agent-testing-workflow.md)) turns a 3-hour visual mystery into a 2-second machine-readable report:
```text
DIV.login-card (#app > main > div.login-card):
  chrome:     rect=(460, 140, 360×420)  computed.width="360px"   bg="rgb(24, 24, 27)"
  purego:     rect=(0,   140, 1248×420) computed.width="1248px"  bg="rgba(0, 0, 0, 0)" [dropped oklch()]
  CAUSE: width rule "calc(100% - 32px)" resolved against 1280px at parse time; background "oklch(0.21 0.006 285)" failed ParseColor
```
