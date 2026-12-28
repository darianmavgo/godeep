package webref

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
)

// gomiumDriver drives one Gomium tab the way apps/gomium/gomiumgio does: load,
// click and type through content.Page, advance timers with Tick and follow
// the page's navigations (PendingNav, PendingPost, URLDirty).
type gomiumDriver struct {
	ctx     context.Context
	f       *fetch.Fetcher
	page    *content.Page
	focused *dom.Node
	w, h    int

	mu   sync.Mutex
	recs []HTTPRecord

	console []string
	bodies  map[string]string // batchexecute URL -> response preview

	mx, my float64 // mouse position
	moved  bool
}

func newGomiumDriver(ctx context.Context, w, h int) *gomiumDriver {
	d := &gomiumDriver{ctx: ctx, w: w, h: h}
	d.f = fetch.New()
	d.f.Automated = func(time.Time) bool { return true }
	d.f.Observe = d.observe
	return d
}

// observe records each wire request (fetch.Fetcher.Observe).
func (d *gomiumDriver) observe(req *http.Request, resp *http.Response, err error) {
	rec := HTTPRecord{Method: req.Method, URL: req.URL.String(), Headers: normalizeHeaders(req.Header)}
	if req.Method != http.MethodGet && req.Method != http.MethodHead && req.GetBody != nil {
		if body, berr := req.GetBody(); berr == nil {
			b, _ := io.ReadAll(io.LimitReader(body, 256<<10))
			_ = body.Close()
			rec.Body = string(b)
		}
	}
	if resp != nil {
		rec.Status = resp.StatusCode
		rec.RespHeaders = pickRespHeaders(resp.Header)
	}
	rec.Error = errString(err)
	d.mu.Lock()
	rec.Seq = len(d.recs) + 1
	d.recs = append(d.recs, rec)
	d.mu.Unlock()
}

func pickRespHeaders(h http.Header) []HeaderKV {
	keep := http.Header{}
	for _, k := range []string{"Location", "Content-Type", "Set-Cookie", "Content-Security-Policy", "Cross-Origin-Opener-Policy"} {
		if vs := h.Values(k); len(vs) > 0 {
			keep[k] = vs
		}
	}
	return normalizeHeaders(keep)
}

func (d *gomiumDriver) records() []HTTPRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]HTTPRecord(nil), d.recs...)
}

func (d *gomiumDriver) options() content.Options {
	return content.Options{
		ViewportWidth:  float64(d.w),
		ViewportHeight: float64(d.h),
		Fetcher:        d.f,
		WallClock:      true,
		Settle:         1500 * time.Millisecond,
	}
}

// collect moves the current page's console errors and jserror reports into
// the driver before the page is replaced.
func (d *gomiumDriver) collect() {
	if d.page == nil {
		return
	}
	for _, c := range d.page.ConsoleSnapshot() {
		if c.Level == "error" {
			d.console = append(d.console, c.Text)
		}
	}
	d.page.ClearConsole()
	for _, n := range d.page.NetworkSnapshot() {
		if strings.Contains(n.URL, "batchexecute") && n.ResBody != "" {
			if d.bodies == nil {
				d.bodies = map[string]string{}
			}
			d.bodies[n.URL] = n.ResBody
		}
	}
}

func (d *gomiumDriver) setPage(p *content.Page) {
	d.collect()
	if d.page != nil {
		_ = d.page.Close()
	}
	d.page = p
	d.focused = nil
	d.moved = false
}

func (d *gomiumDriver) load(raw string) error {
	p, err := content.LoadWithOptions(d.ctx, raw, d.options())
	if p != nil {
		d.setPage(p)
	}
	return err
}

func (d *gomiumDriver) loadPost(sub content.FormSubmission) error {
	p, err := content.LoadFormPost(d.ctx, sub, d.options())
	if p != nil {
		d.setPage(p)
	}
	return err
}

// apply follows a click or key result like gomiumgio's applyWebResult.
func (d *gomiumDriver) apply(res content.ClickResult) error {
	if res.Blur {
		d.focused = nil
	} else if res.Focus != nil {
		d.focused = res.Focus
	}
	if res.Post != nil {
		return d.loadPost(*res.Post)
	}
	if res.Navigate != "" {
		return d.load(res.Navigate)
	}
	return d.drain()
}

// drain follows navigations the page's scripts asked for.
func (d *gomiumDriver) drain() error {
	p := d.page
	if p == nil {
		return nil
	}
	p.URLDirty = false
	if p.PendingReload {
		p.PendingReload = false
		return d.load(p.URL)
	}
	if p.PendingPost != nil {
		sub := *p.PendingPost
		p.PendingPost = nil
		return d.loadPost(sub)
	}
	if next := strings.TrimSpace(p.PendingNav); next != "" {
		p.PendingNav = ""
		if abs, err := p.Resolve(next); err == nil {
			next = abs
		}
		return d.load(next)
	}
	return nil
}

// pump runs the page's event loop until done reports true or timeout.
func (d *gomiumDriver) pump(timeout time.Duration, done func() bool) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		if d.page != nil {
			d.page.Tick()
			if err := d.drain(); err != nil {
				return false, err
			}
		}
		if done != nil && done() {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		select {
		case <-d.ctx.Done():
			return false, d.ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (d *gomiumDriver) query(sel string) *dom.Node {
	if d.page == nil {
		return nil
	}
	return queryFirst(d.page.Doc, sel)
}

// rect returns n's layout box after a fresh layout.
func (d *gomiumDriver) rect(n *dom.Node) (x, y, w, h float64, ok bool) {
	if d.page == nil || n == nil {
		return 0, 0, 0, 0, false
	}
	d.page.LayoutBox(float64(d.w), d.focused)
	return d.page.Rect(n)
}

// click clicks the center of n's box and reports where and what the hit
// test found there.
func (d *gomiumDriver) click(n *dom.Node) (string, error) {
	x, y, w, h, ok := d.rect(n)
	if !ok || w <= 0 || h <= 0 {
		return fmt.Sprintf("%s has no layout box", domNodeSegment(n)), errNoNode
	}
	cx, cy := x+w/2, y+h/2
	d.moveTo(cx, cy)
	hit := d.page.HitTest(cx, cy)
	desc := fmt.Sprintf("%s box (%.0f,%.0f %.0fx%.0f) center hit %s", domNodeSegment(n), x, y, w, h, nodePath(hit, 3))
	if hit == nil || (hit != n && !n.Contains(hit)) {
		desc += " (MISSES target)"
	}
	return desc, d.apply(d.page.Click(cx, cy, d.focused))
}

// focus clicks n, and if the click did not focus it (the hit landed on an
// overlay), focuses it the way gomiumgio's setWebFocused does.
func (d *gomiumDriver) focus(n *dom.Node) (string, error) {
	desc, err := d.click(n)
	if err != nil && err != errNoNode {
		return desc, err
	}
	if d.focused != n && d.page != nil {
		d.focused = n
		if d.page.JSDOM != nil && d.page.Runtime != nil {
			id := d.page.JSDOM.ID(n)
			_, _ = d.page.Runtime.Call("__focusByID", id)
		}
		desc += "; focused via element.focus()"
	}
	return desc, nil
}

// moveTo moves the mouse to (x, y) along a short trail, the way a hand does,
// letting the page's timers run between steps.
func (d *gomiumDriver) moveTo(x, y float64) {
	if d.page == nil {
		return
	}
	fx, fy := d.mx, d.my
	if !d.moved {
		fx, fy = x-180, y+120
	}
	const steps = 8
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		d.page.MouseMove(fx+(x-fx)*t, fy+(y-fy)*t)
		_, _ = d.pump(18*time.Millisecond, nil)
	}
	d.mx, d.my, d.moved = x, y, true
}

// typeText types s one key at a time with a person's rhythm (~40 ms per
// key), running the page's event loop between keys.
func (d *gomiumDriver) typeText(s string) error {
	for _, r := range s {
		if d.focused == nil {
			return fmt.Errorf("lost focus while typing")
		}
		if err := d.apply(d.page.KeyInput(d.focused, content.KeyInputEvent{Text: string(r)})); err != nil {
			return err
		}
		if _, err := d.pump(40*time.Millisecond, nil); err != nil {
			return err
		}
	}
	return nil
}

func (d *gomiumDriver) key(name string) error {
	if d.page == nil {
		return nil
	}
	return d.apply(d.page.KeyInput(d.focused, content.KeyInputEvent{Key: name}))
}

func (d *gomiumDriver) screenshot(path string) error {
	if d.page == nil {
		return fmt.Errorf("no page")
	}
	dst := image.NewNRGBA(image.Rect(0, 0, d.w, d.h))
	d.page.RenderViewport(dst, 1, d.focused)
	return writePNG(path, dst)
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func (d *gomiumDriver) value(n *dom.Node) string {
	if d.page != nil && d.page.JSDOM != nil && d.page.Runtime != nil {
		id := d.page.JSDOM.ID(n)
		if v, err := d.page.Runtime.Call("__controlValue", id); err == nil {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return n.Get("value")
}

// evalString evaluates a JS expression that yields a string. EvalValue
// formats results like the DevTools console, so strings come back quoted.
func (d *gomiumDriver) evalString(src string) (string, error) {
	if d.page == nil || d.page.Runtime == nil {
		return "", fmt.Errorf("no JS runtime")
	}
	v, err := d.page.Runtime.EvalValue(src, "authcheck")
	if err != nil {
		return "", err
	}
	return unquoteConsole(v), nil
}

// unquoteConsole undoes the console formatting of a string result.
func unquoteConsole(v string) string {
	var s string
	if strings.HasPrefix(v, `"`) && json.Unmarshal([]byte(v), &s) == nil {
		return s
	}
	return v
}

// nodePath describes n and up to depth ancestors ("div.x > button > span").
func nodePath(n *dom.Node, depth int) string {
	if n == nil {
		return "(nothing)"
	}
	if n.Type == dom.TypeText {
		n = n.Parent
	}
	var parts []string
	for cur := n; cur != nil && len(parts) < depth; cur = cur.Parent {
		if seg := domNodeSegment(cur); seg != "" {
			parts = append([]string{seg}, parts...)
		}
	}
	return strings.Join(parts, " > ")
}

// visibleText is n's text without script, style, template and noscript,
// whitespace collapsed.
func visibleText(n *dom.Node) string {
	var b strings.Builder
	var walk func(*dom.Node)
	walk = func(c *dom.Node) {
		if c == nil {
			return
		}
		if c.Type == dom.TypeElement {
			switch c.Tag {
			case "script", "style", "template", "noscript", "head":
				return
			}
			if strings.EqualFold(c.Get("aria-hidden"), "true") || c.HasAttr("hidden") {
				return
			}
		}
		if c.Type == dom.TypeText {
			b.WriteString(c.Text)
			b.WriteByte(' ')
		}
		for _, ch := range c.Children {
			walk(ch)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// passwordPrompt reports whether the page shows a real password input: one
// with a layout box, not Google's hidden password-manager decoy
// (name="hiddenPassword", aria-hidden) and not inside a hidden subtree.
func (d *gomiumDriver) passwordPrompt() (*dom.Node, bool) {
	if d.page == nil {
		return nil, false
	}
	nodes, _ := queryAll(d.page.Doc, `input[type="password"]`)
	for _, n := range nodes {
		if isDecoyPassword(n) {
			continue
		}
		if _, _, w, h, ok := d.rect(n); ok && w > 0 && h > 0 {
			return n, true
		}
	}
	return nil, false
}

func isDecoyPassword(n *dom.Node) bool {
	if n.Get("name") == "hiddenPassword" || strings.EqualFold(n.Get("aria-hidden"), "true") || n.Get("tabindex") == "-1" {
		return true
	}
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		if cur.Type == dom.TypeElement && (cur.HasAttr("hidden") || strings.EqualFold(cur.Get("aria-hidden"), "true")) {
			return true
		}
	}
	return false
}

func (d *gomiumDriver) bodyText() string {
	if d.page == nil || d.page.Doc == nil {
		return ""
	}
	if body := d.page.Doc.First("body"); body != nil {
		return visibleText(body)
	}
	return ""
}

func (d *gomiumDriver) heading() string {
	if d.page == nil {
		return ""
	}
	for _, sel := range []string{"h1#headingText", "h1", "h2"} {
		if n := d.query(sel); n != nil {
			if t := visibleText(n); t != "" {
				return t
			}
		}
	}
	return d.page.Title
}

func (d *gomiumDriver) finish(fl *AuthFlow) {
	d.collect()
	fl.HTTP = d.records()
	for i := range fl.HTTP {
		if b, ok := d.bodies[fl.HTTP[i].URL]; ok {
			fl.HTTP[i].RespBody = b
		}
	}
	fl.ConsoleErrors = d.console
	for _, r := range fl.HTTP {
		if IsJSErrorReport(r.Method, r.URL) {
			fl.JSErrorPosts++
		}
	}
	if d.page != nil {
		fl.FinalURL = d.page.URL
		fl.Heading = d.heading()
		if body := d.page.Doc.First("body"); body != nil {
			fl.Text = truncate(visibleText(body), 400)
		}
		_ = d.page.Close()
	}
}

func runGomiumAuth(ctx context.Context, site string, opt AuthCheckOptions) *AuthFlow {
	fl := &AuthFlow{Engine: "gomium", Site: site}
	d := newGomiumDriver(ctx, opt.Width, opt.Height)
	if opt.GomiumUA != "" {
		d.f.SetUserAgent(opt.GomiumUA)
	}
	fl.UserAgent = d.f.GetUserAgent()
	fl.EngineVersion = "Gomium"
	defer d.finish(fl)
	switch site {
	case AuthSiteGoogle:
		gomiumGoogle(d, fl, opt)
	case AuthSiteGitHub:
		gomiumGitHub(d, fl, opt)
	}
	return fl
}

const googleIdentifierSel = `input#identifierId, input[type="email"]`

func jsErrorCount(recs []HTTPRecord) int {
	n := 0
	for _, r := range recs {
		if IsJSErrorReport(r.Method, r.URL) {
			n++
		}
	}
	return n
}

func gomiumGoogle(d *gomiumDriver, fl *AuthFlow, opt AuthCheckOptions) {
	shot := func(name string) {
		p := filepath.Join(opt.OutDir, name)
		if err := d.screenshot(p); err == nil {
			fl.Screenshots = append(fl.Screenshots, p)
		}
	}
	// Step 1: load and find the identifier input.
	if err := d.load(GoogleSignInURL); err != nil {
		fl.step("1 load", false, "%v", err)
		fl.Err = err.Error()
		return
	}
	var input *dom.Node
	_, _ = d.pump(5*time.Second, func() bool { input = d.query(googleIdentifierSel); return input != nil })
	fl.FinalURL = d.page.URL
	if input == nil {
		fl.step("1 identifier", false, "no %s at %s (heading %q)", googleIdentifierSel, d.page.URL, d.heading())
		shot("gomium-google-step1.png")
		fl.Screen = GoogleScreen(d.page.URL)
		return
	}
	x, y, w, h, ok := d.rect(input)
	d.collect()
	laidOut := ok && w > 0 && h > 0
	lang := ""
	if html := d.page.Doc.First("html"); html != nil {
		lang = html.Get("lang")
	}
	fl.step("1 identifier", laidOut && strings.HasPrefix(lang, "en"),
		"%s at (%.0f,%.0f %.0fx%.0f) lang=%q heading %q", domNodeSegment(input), x, y, w, h, lang, d.heading())
	fl.step("1 errors", jsErrorCount(d.records()) == 0 && len(d.console) == 0,
		"%d jserror POSTs, %d console errors", jsErrorCount(d.records()), len(d.console))
	shot("gomium-google-step1.png")
	fl.API = d.apiSurface()
	// Let BotGuard initialise before interacting, as the Chromium run does
	// (clicking Next ~100 ms after load gets "E:not a function" as bgRequest).
	_, _ = d.pump(1500*time.Millisecond, nil)

	// Step 2: focus, type the test identifier, click Next.
	desc, err := d.focus(input)
	if err != nil {
		fl.step("2 focus", false, "%s: %v", desc, err)
		return
	}
	if err := d.typeText(opt.Email); err != nil {
		fl.step("2 type", false, "%v", err)
		return
	}
	typed := d.value(input)
	fl.step("2 type", typed == opt.Email, "focus: %s; value %q", desc, typed)

	next := d.query("#identifierNext button")
	if next == nil {
		next = d.query("#identifierNext")
	}
	startURL := d.page.URL
	if next != nil {
		desc, err := d.click(next)
		fl.step("2 click Next", err == nil && !strings.Contains(desc, "MISSES"), "%s", desc)
	} else {
		err := d.key("Enter")
		fl.step("2 click Next", false, "no #identifierNext; pressed Enter (%v)", err)
	}

	// Step 3: wait for Google's answer.
	start := time.Now()
	reached, err := d.pump(opt.Wait, func() bool {
		if d.page == nil {
			return false
		}
		if s := GoogleOutcome(d.page.URL, d.bodyText()); s != "identifier" && s != "other" {
			return true
		}
		_, pw := d.passwordPrompt()
		return pw
	})
	if err != nil {
		fl.Err = err.Error()
	}
	fl.FinalURL = d.page.URL
	fl.Screen = GoogleOutcome(d.page.URL, d.bodyText())
	_, fl.PasswordReached = d.passwordPrompt()
	if fl.Screen == "password" {
		fl.PasswordReached = true
	}
	moved := d.page.URL != startURL
	fl.step("3 response", reached, "after %s: screen %s, url changed %v, %d requests",
		time.Since(start).Round(100*time.Millisecond), fl.Screen, moved, len(d.records()))
	shot("gomium-google-step2.png")
}

func gomiumGitHub(d *gomiumDriver, fl *AuthFlow, opt AuthCheckOptions) {
	if err := d.load(GitHubLoginURL); err != nil {
		fl.step("1 load", false, "%v", err)
		fl.Err = err.Error()
		return
	}
	_, _ = d.pump(3*time.Second, func() bool { return d.query("#login_field") != nil })
	login, pw := d.query("#login_field"), d.query("#password")
	tok := d.query(`input[name="authenticity_token"]`)
	tokLen := 0
	if tok != nil {
		tokLen = len(tok.Get("value"))
	}
	fl.step("1 form", login != nil && pw != nil && tokLen > 0,
		"#login_field %v, #password %v, authenticity_token %d bytes (type %q)",
		login != nil, pw != nil, tokLen, nodeAttr(tok, "type"))
	fl.FinalURL = d.page.URL
	fl.API = d.apiSurface()
	if login == nil || pw == nil {
		fl.Screen = "no-form"
		return
	}
	desc, err := d.focus(login)
	if err != nil {
		fl.step("2 focus login", false, "%s: %v", desc, err)
		return
	}
	if err := d.typeText(opt.User); err != nil {
		fl.step("2 type", false, "%v", err)
		return
	}
	fl.step("2 type", d.value(login) == opt.User, "focus: %s; value %q", desc, d.value(login))
	if err := d.key("Tab"); err != nil {
		fl.step("2 Tab", false, "%v", err)
		return
	}
	_, _ = d.pump(300*time.Millisecond, nil)
	focusedIsPw := d.focused == pw
	activeID := ""
	if d.page.Runtime != nil {
		activeID, _ = d.evalString(`(document.activeElement && document.activeElement.id) || ""`)
	}
	_, _, w, h, ok := d.rect(pw)
	ready := focusedIsPw && activeID == "password" && ok && w > 0 && h > 0 && pw.Get("type") == "password"
	fl.step("2 Tab -> #password", ready, "focused %s, document.activeElement #%s, box %.0fx%.0f",
		nodePath(d.focused, 1), activeID, w, h)
	fl.PasswordReached = ready
	fl.Screen = "login"
	if ready {
		fl.Screen = "password-focused"
	}
	p := filepath.Join(opt.OutDir, "gomium-github-ready.png")
	if err := d.screenshot(p); err == nil {
		fl.Screenshots = append(fl.Screenshots, p)
	}
}

func nodeAttr(n *dom.Node, k string) string {
	if n == nil {
		return ""
	}
	return n.Get(k)
}

// apiSurface runs the API-surface probe in the page.
func (d *gomiumDriver) apiSurface() APISurface {
	s, err := d.evalString(apiSurfaceJS)
	if err != nil {
		return nil
	}
	api, _ := ParseAPISurface(s)
	return api
}
