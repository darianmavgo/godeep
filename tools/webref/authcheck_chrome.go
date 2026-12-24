package webref

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// chromeAuth drives the same sign-in flow in real Chromium over CDP and
// records every request with the headers Chromium put on the wire
// (Network.requestWillBeSentExtraInfo, which includes Cookie and Sec-Ch-Ua*).
type chromeAuth struct {
	ctx  context.Context
	sess *chromeSession

	mu      sync.Mutex
	reqs    []*chromeReq
	byID    map[string][]*chromeReq // requestId -> hops (redirects reuse the id)
	extra   map[string][]map[string]string
	console []string
	viaGo   []ViaGoResult
	done    chan struct{}

	mx, my float64 // mouse position
	moved  bool
}

type chromeReq struct {
	id      string
	rec     HTTPRecord
	headers map[string]string // from requestWillBeSent (no cookies)
}

func (c *chromeAuth) events() {
	defer close(c.done)
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.sess.cdp.readDone:
			return
		case ev := <-c.sess.cdp.events:
			if ev.Method == "Fetch.requestPaused" {
				go c.relayViaGo(ev.Params)
				continue
			}
			c.record(ev)
		}
	}
}

func (c *chromeAuth) record(ev cdpMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch ev.Method {
	case "Network.requestWillBeSent":
		var p struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL      string            `json:"url"`
				Method   string            `json:"method"`
				Headers  map[string]string `json:"headers"`
				PostData string            `json:"postData"`
				Entries  []struct {
					Bytes string `json:"bytes"`
				} `json:"postDataEntries"`
			} `json:"request"`
		}
		if json.Unmarshal(ev.Params, &p) != nil || strings.HasPrefix(p.Request.URL, "data:") || strings.HasPrefix(p.Request.URL, "about:") {
			return
		}
		body := p.Request.PostData
		if body == "" && len(p.Request.Entries) > 0 {
			var sb strings.Builder
			for _, e := range p.Request.Entries {
				if b, err := base64.StdEncoding.DecodeString(e.Bytes); err == nil {
					sb.Write(b)
				}
			}
			body = sb.String()
		}
		r := &chromeReq{id: p.RequestID, headers: p.Request.Headers, rec: HTTPRecord{
			Seq: len(c.reqs) + 1, Method: p.Request.Method, URL: p.Request.URL, Body: body,
		}}
		c.reqs = append(c.reqs, r)
		c.byID[p.RequestID] = append(c.byID[p.RequestID], r)
	case "Network.requestWillBeSentExtraInfo":
		var p struct {
			RequestID string            `json:"requestId"`
			Headers   map[string]string `json:"headers"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			c.extra[p.RequestID] = append(c.extra[p.RequestID], p.Headers)
		}
	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Response  struct {
				Status  int               `json:"status"`
				Headers map[string]string `json:"headers"`
			} `json:"response"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			if hops := c.byID[p.RequestID]; len(hops) > 0 {
				last := hops[len(hops)-1]
				last.rec.Status = p.Response.Status
				last.rec.RespHeaders = pickRespHeaders(toHeader(p.Response.Headers))
			}
		}
	case "Network.loadingFailed":
		var p struct {
			RequestID string `json:"requestId"`
			ErrorText string `json:"errorText"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			if hops := c.byID[p.RequestID]; len(hops) > 0 {
				hops[len(hops)-1].rec.Error = p.ErrorText
			}
		}
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.Type == "error" {
			var parts []string
			for _, a := range p.Args {
				if a.Value != nil {
					parts = append(parts, fmt.Sprint(a.Value))
				} else {
					parts = append(parts, a.Description)
				}
			}
			c.console = append(c.console, strings.Join(parts, " "))
		}
	case "Runtime.exceptionThrown":
		var p struct {
			Details struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			c.console = append(c.console, strings.TrimSpace(p.Details.Text+" "+p.Details.Exception.Description))
		}
	}
}

func toHeader(m map[string]string) map[string][]string {
	h := map[string][]string{}
	for k, v := range m {
		h[k] = []string{v}
	}
	return h
}

// records pairs each hop with its ExtraInfo headers (the k-th hop of a
// requestId with its k-th ExtraInfo event) and returns them in send order.
func (c *chromeAuth) records() []HTTPRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]HTTPRecord, 0, len(c.reqs))
	for _, r := range c.reqs {
		hdr := r.headers
		hops := c.byID[r.id]
		for k, h := range hops {
			if h == r && k < len(c.extra[r.id]) {
				hdr = c.extra[r.id][k]
			}
		}
		rec := r.rec
		rec.Headers = normalizeHeaders(toHeader(hdr))
		out = append(out, rec)
	}
	return out
}

func (c *chromeAuth) eval(expr string, out any) error {
	raw, err := c.sess.cdp.call(c.ctx, "Runtime.evaluate", map[string]any{
		"expression": expr, "returnByValue": true, "awaitPromise": true,
	})
	if err != nil {
		return err
	}
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if res.Exception != nil {
		return fmt.Errorf("eval: %s", res.Exception.Text)
	}
	if out == nil || len(res.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(res.Result.Value, out)
}

type chromeElem struct {
	Found   bool    `json:"found"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
	Tag     string  `json:"tag"`
	ID      string  `json:"id"`
	Hit     string  `json:"hit"`
	HitsIt  bool    `json:"hitsIt"`
	Value   string  `json:"value"`
	Focused bool    `json:"focused"`
}

// elem finds the first match of a querySelector selector list and its box.
func (c *chromeAuth) elem(sel string) chromeElem {
	var e chromeElem
	js := fmt.Sprintf(`(() => {
  const el = document.querySelector(%q);
  if (!el) return {found: false};
  const r = el.getBoundingClientRect();
  const cx = r.left + r.width/2, cy = r.top + r.height/2;
  const hit = document.elementFromPoint(cx, cy);
  const seg = (n) => n ? n.tagName.toLowerCase() + (n.id ? '#' + n.id : '') : '(nothing)';
  return {found: true, x: r.left, y: r.top, w: r.width, h: r.height, tag: el.tagName.toLowerCase(), id: el.id,
    hit: seg(hit), hitsIt: !!hit && (hit === el || el.contains(hit)), value: String(el.value ?? ''),
    focused: document.activeElement === el};
})()`, sel)
	_ = c.eval(js, &e)
	return e
}

func (c *chromeAuth) waitElem(sel string, timeout time.Duration) chromeElem {
	deadline := time.Now().Add(timeout)
	for {
		e := c.elem(sel)
		if (e.Found && e.W > 0 && e.H > 0) || time.Now().After(deadline) || c.ctx.Err() != nil {
			return e
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (c *chromeAuth) clickAt(x, y float64) error {
	// The same trail as the Gomium driver's moveTo.
	fx, fy := c.mx, c.my
	if !c.moved {
		fx, fy = x-180, y+120
	}
	for i := 1; i <= 8; i++ {
		t := float64(i) / 8
		if _, err := c.sess.cdp.call(c.ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": fx + (x-fx)*t, "y": fy + (y-fy)*t}); err != nil {
			return err
		}
		time.Sleep(18 * time.Millisecond)
	}
	c.mx, c.my, c.moved = x, y, true
	for _, typ := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		p := map[string]any{"type": typ, "x": x, "y": y}
		if typ != "mouseMoved" {
			p["button"] = "left"
			p["clickCount"] = 1
		}
		if _, err := c.sess.cdp.call(c.ctx, "Input.dispatchMouseEvent", p); err != nil {
			return err
		}
	}
	return nil
}

func (c *chromeAuth) typeText(s string) error {
	for _, r := range s {
		t := string(r)
		if _, err := c.sess.cdp.call(c.ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "text": t, "key": t, "unmodifiedText": t}); err != nil {
			return err
		}
		if _, err := c.sess.cdp.call(c.ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": t}); err != nil {
			return err
		}
		time.Sleep(40 * time.Millisecond)
	}
	return nil
}

func (c *chromeAuth) pressKey(key, code string, keyCode int) error {
	for _, typ := range []string{"rawKeyDown", "keyUp"} {
		if _, err := c.sess.cdp.call(c.ctx, "Input.dispatchKeyEvent", map[string]any{
			"type": typ, "key": key, "code": code, "windowsVirtualKeyCode": keyCode,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (c *chromeAuth) screenshot(path string) error {
	raw, err := c.sess.cdp.call(c.ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return err
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	b, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

type chromePageState struct {
	URL      string `json:"url"`
	Heading  string `json:"heading"`
	Text     string `json:"text"`
	Password bool   `json:"password"`
}

const chromeStateJS = `(() => {
  const vis = (el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0 && getComputedStyle(el).visibility !== 'hidden'; };
  const pw = [...document.querySelectorAll('input[type="password"]')].some(el =>
    el.name !== 'hiddenPassword' && el.getAttribute('aria-hidden') !== 'true' && el.tabIndex !== -1 && vis(el));
  const h = document.querySelector('h1#headingText') || document.querySelector('h1') || document.querySelector('h2');
  return {url: location.href, heading: h ? h.innerText.trim() : document.title,
    text: (document.body ? document.body.innerText : '').replace(/\s+/g, ' ').slice(0, 2000), password: pw};
})()`

func (c *chromeAuth) state() chromePageState {
	var s chromePageState
	_ = c.eval(chromeStateJS, &s)
	return s
}

// browserIdentity reads the real browser's version and, in headless mode,
// overrides the "HeadlessChrome" User-Agent and brand with the headful ones
// so Chromium is a fair reference (the same binary as a windowed browser).
func (c *chromeAuth) browserIdentity(headful bool) (product, ua string, err error) {
	raw, err := c.sess.cdp.call(c.ctx, "Browser.getVersion", nil)
	if err != nil {
		return "", "", err
	}
	var v struct {
		Product   string `json:"product"`
		UserAgent string `json:"userAgent"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", "", err
	}
	if headful || !strings.Contains(v.UserAgent, "HeadlessChrome") {
		return v.Product, v.UserAgent, nil
	}
	ua = strings.ReplaceAll(v.UserAgent, "HeadlessChrome", "Chrome")
	var meta struct {
		Brands []struct {
			Brand   string `json:"brand"`
			Version string `json:"version"`
		} `json:"brands"`
		FullVersionList []struct {
			Brand   string `json:"brand"`
			Version string `json:"version"`
		} `json:"fullVersionList"`
		Platform        string `json:"platform"`
		PlatformVersion string `json:"platformVersion"`
		Architecture    string `json:"architecture"`
		Model           string `json:"model"`
		Mobile          bool   `json:"mobile"`
		Bitness         string `json:"bitness"`
		Wow64           bool   `json:"wow64"`
		FullVersion     string `json:"uaFullVersion"`
	}
	// navigator.userAgentData exists only in secure contexts, which
	// about:blank is not; chrome://version is.
	if _, err := c.sess.cdp.call(c.ctx, "Page.navigate", map[string]any{"url": "chrome://version/"}); err == nil {
		time.Sleep(300 * time.Millisecond)
	}
	if err := c.eval(`navigator.userAgentData.getHighEntropyValues(["platformVersion","architecture","model","fullVersionList","bitness","wow64","uaFullVersion"])`, &meta); err != nil || len(meta.Brands) == 0 {
		return v.Product, ua, fmt.Errorf("read userAgentData: %v", err)
	}
	fix := func(b string) string {
		if b == "HeadlessChrome" {
			return "Chromium"
		}
		return b
	}
	type bv struct {
		Brand   string `json:"brand"`
		Version string `json:"version"`
	}
	var brands, full []bv
	seen := map[string]bool{}
	for _, b := range meta.Brands {
		if n := fix(b.Brand); !seen[n] {
			seen[n] = true
			brands = append(brands, bv{n, b.Version})
		}
	}
	seen = map[string]bool{}
	for _, b := range meta.FullVersionList {
		if n := fix(b.Brand); !seen[n] {
			seen[n] = true
			full = append(full, bv{n, b.Version})
		}
	}
	_, err = c.sess.cdp.call(c.ctx, "Network.setUserAgentOverride", map[string]any{
		"userAgent":      ua,
		"acceptLanguage": "en-US,en",
		"platform":       navPlatformFor(ua),
		"userAgentMetadata": map[string]any{
			"brands": brands, "fullVersionList": full, "fullVersion": meta.FullVersion,
			"platform": meta.Platform, "platformVersion": meta.PlatformVersion,
			"architecture": meta.Architecture, "model": meta.Model, "mobile": meta.Mobile,
			"bitness": meta.Bitness, "wow64": meta.Wow64,
		},
	})
	return v.Product, ua, err
}

func navPlatformFor(ua string) string {
	switch {
	case strings.Contains(ua, "Windows"):
		return "Win32"
	case strings.Contains(ua, "Macintosh"):
		return "MacIntel"
	}
	return "Linux x86_64"
}

func runChromiumAuth(ctx context.Context, site, chromePath string, opt AuthCheckOptions) *AuthFlow {
	fl := &AuthFlow{Engine: "chromium", Site: site}
	sess, err := startChrome(ctx, chromePath, opt.Width, opt.Height, opt.Headful,
		"--disable-blink-features=AutomationControlled", "--lang=en-US")
	if err != nil {
		fl.Err = err.Error()
		return fl
	}
	defer sess.close()
	c := &chromeAuth{ctx: ctx, sess: sess, byID: map[string][]*chromeReq{}, extra: map[string][]map[string]string{}, done: make(chan struct{})}
	go c.events()
	for _, m := range []string{"Page.enable", "Network.enable", "Runtime.enable"} {
		if _, err := sess.cdp.call(ctx, m, nil); err != nil {
			fl.Err = err.Error()
			return fl
		}
	}
	_, _ = sess.cdp.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": opt.Width, "height": opt.Height, "deviceScaleFactor": 1, "mobile": false,
	})
	if fl.EngineVersion, fl.UserAgent, err = c.browserIdentity(opt.Headful); err != nil {
		fl.step("0 identity", false, "%v", err)
	}

	defer func() {
		st := c.state()
		fl.FinalURL, fl.Heading, fl.Text = st.URL, st.Heading, st.Text
		fl.HTTP = c.records()
		c.attachBatchBodies(fl.HTTP)
		c.mu.Lock()
		fl.ConsoleErrors = append([]string(nil), c.console...)
		c.mu.Unlock()
		for _, r := range fl.HTTP {
			if IsJSErrorReport(r.Method, r.URL) {
				fl.JSErrorPosts++
			}
		}
	}()
	shot := func(name string) {
		p := filepath.Join(opt.OutDir, name)
		if err := c.screenshot(p); err == nil {
			fl.Screenshots = append(fl.Screenshots, p)
		}
	}
	navigate := func(u string) bool {
		if _, err := sess.cdp.call(ctx, "Page.navigate", map[string]any{"url": u}); err != nil {
			fl.step("1 load", false, "%v", err)
			fl.Err = err.Error()
			return false
		}
		return true
	}

	switch site {
	case AuthSiteGoogle:
		if opt.ViaGo {
			if err := c.enableViaGo(); err != nil {
				fl.step("0 via-go", false, "Fetch.enable: %v", err)
			}
			defer func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				fl.ViaGo = append(fl.ViaGo, c.viaGo...)
				for _, v := range c.viaGo {
					fl.step("2 via-go", v.Err == "", "%s sent by Go net/http (%s) with Chromium's headers+cookies: HTTP %d, %d bytes, verdict %s %s",
						GoogleLookupRPC, v.Proto, v.Status, v.BodyBytes, v.Verdict, v.Err)
				}
			}()
		}
		if !navigate(GoogleSignInURL) {
			return fl
		}
		in := c.waitElem(googleIdentifierSel, 15*time.Second)
		st := c.state()
		fl.FinalURL = st.URL
		if !in.Found {
			fl.step("1 identifier", false, "no %s at %s", googleIdentifierSel, st.URL)
			shot("chromium-google-step1.png")
			fl.Screen = GoogleScreen(st.URL)
			return fl
		}
		var lang string
		_ = c.eval(`document.documentElement.lang`, &lang)
		fl.step("1 identifier", in.W > 0 && strings.HasPrefix(lang, "en"), "%s#%s at (%.0f,%.0f %.0fx%.0f) lang=%q heading %q", in.Tag, in.ID, in.X, in.Y, in.W, in.H, lang, st.Heading)
		time.Sleep(1500 * time.Millisecond) // let BotGuard initialise, as a person would
		recs := c.records()
		c.mu.Lock()
		nc := len(c.console)
		c.mu.Unlock()
		fl.step("1 errors", jsErrorCount(recs) == 0 && nc == 0, "%d jserror POSTs, %d console errors", jsErrorCount(recs), nc)
		shot("chromium-google-step1.png")
		fl.API = c.apiSurface()

		_ = c.clickAt(in.X+in.W/2, in.Y+in.H/2)
		if !c.elem(googleIdentifierSel).Focused {
			// The first click can land while the page is still hydrating;
			// click again, then fall back to focus() as the Gomium driver does.
			time.Sleep(500 * time.Millisecond)
			_ = c.clickAt(in.X+in.W/2, in.Y+in.H/2)
			if !c.elem(googleIdentifierSel).Focused {
				var ignored any
				_ = c.eval(`(document.querySelector('input#identifierId, input[type="email"]')||{focus(){}}).focus()`, &ignored)
			}
		}
		_ = c.typeText(opt.Email)
		in = c.elem(googleIdentifierSel)
		fl.step("2 type", in.Value == opt.Email, "focused %v; value %q", in.Focused, in.Value)
		next := c.elem("#identifierNext button")
		if !next.Found {
			next = c.elem("#identifierNext")
		}
		if next.Found {
			_ = c.clickAt(next.X+next.W/2, next.Y+next.H/2)
			fl.step("2 click Next", next.HitsIt, "%s box (%.0f,%.0f %.0fx%.0f) center hit %s", next.Tag, next.X, next.Y, next.W, next.H, next.Hit)
		} else {
			_ = c.pressKey("Enter", "Enter", 13)
			fl.step("2 click Next", false, "no #identifierNext; pressed Enter")
		}
		start := time.Now()
		reached := false
		for time.Since(start) < opt.Wait && ctx.Err() == nil {
			st = c.state()
			s := GoogleOutcome(st.URL, st.Text)
			if (s != "identifier" && s != "other") || st.Password {
				reached = true
				// let the new screen render before the screenshot
				time.Sleep(800 * time.Millisecond)
				st = c.state()
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		fl.FinalURL = st.URL
		fl.Screen = GoogleOutcome(st.URL, st.Text)
		fl.PasswordReached = st.Password || fl.Screen == "password"
		fl.step("3 response", reached, "after %s: screen %s, %d requests", time.Since(start).Round(100*time.Millisecond), fl.Screen, len(c.records()))
		shot("chromium-google-step2.png")

	case AuthSiteGitHub:
		if !navigate(GitHubLoginURL) {
			return fl
		}
		login := c.waitElem("#login_field", 15*time.Second)
		pw := c.elem("#password")
		var tok struct {
			N    int    `json:"n"`
			Type string `json:"type"`
		}
		_ = c.eval(`(() => { const t = document.querySelector('input[name="authenticity_token"]'); return t ? {n: t.value.length, type: t.type} : {n: 0, type: ''}; })()`, &tok)
		fl.step("1 form", login.Found && pw.Found && tok.N > 0, "#login_field %v, #password %v, authenticity_token %d bytes (type %q)", login.Found, pw.Found, tok.N, tok.Type)
		fl.API = c.apiSurface()
		if !login.Found || !pw.Found {
			fl.Screen = "no-form"
			return fl
		}
		_ = c.clickAt(login.X+login.W/2, login.Y+login.H/2)
		_ = c.typeText(opt.User)
		login = c.elem("#login_field")
		fl.step("2 type", login.Value == opt.User, "focused %v; value %q", login.Focused, login.Value)
		_ = c.pressKey("Tab", "Tab", 9)
		time.Sleep(300 * time.Millisecond)
		pw = c.elem("#password")
		var active string
		_ = c.eval(`(document.activeElement && document.activeElement.id) || ""`, &active)
		fl.step("2 Tab -> #password", pw.Focused, "document.activeElement #%s, box %.0fx%.0f", active, pw.W, pw.H)
		fl.PasswordReached = pw.Focused && pw.W > 0
		fl.Screen = "login"
		if fl.PasswordReached {
			fl.Screen = "password-focused"
		}
		shot("chromium-github-ready.png")
	}
	return fl
}

// attachBatchBodies fetches batchexecute response bodies from Chromium.
func (c *chromeAuth) attachBatchBodies(recs []HTTPRecord) {
	c.mu.Lock()
	ids := map[string]string{} // url -> requestId
	for _, r := range c.reqs {
		if strings.Contains(r.rec.URL, "batchexecute") {
			ids[r.rec.URL] = r.id
		}
	}
	c.mu.Unlock()
	for i := range recs {
		id, ok := ids[recs[i].URL]
		if !ok {
			continue
		}
		raw, err := c.sess.cdp.call(c.ctx, "Network.getResponseBody", map[string]any{"requestId": id})
		if err != nil {
			continue
		}
		var rb struct {
			Body          string `json:"body"`
			Base64Encoded bool   `json:"base64Encoded"`
		}
		if json.Unmarshal(raw, &rb) == nil {
			body := rb.Body
			if rb.Base64Encoded {
				if b, err := base64.StdEncoding.DecodeString(body); err == nil {
					body = string(b)
				}
			}
			recs[i].RespBody = truncate(body, 4096)
		}
	}
}

// chromiumUserAgent starts Chromium briefly and returns its windowed
// (non-headless) User-Agent.
func chromiumUserAgent(ctx context.Context, chromePath string, opt AuthCheckOptions) (string, error) {
	sess, err := startChrome(ctx, chromePath, opt.Width, opt.Height, opt.Headful)
	if err != nil {
		return "", err
	}
	defer sess.close()
	raw, err := sess.cdp.call(ctx, "Browser.getVersion", nil)
	if err != nil {
		return "", err
	}
	var v struct {
		UserAgent string `json:"userAgent"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	return strings.ReplaceAll(v.UserAgent, "HeadlessChrome", "Chrome"), nil
}

// apiSurface runs the API-surface probe in the page.
func (c *chromeAuth) apiSurface() APISurface {
	var s string
	if err := c.eval(apiSurfaceJS, &s); err != nil {
		return nil
	}
	api, _ := ParseAPISurface(s)
	return api
}
