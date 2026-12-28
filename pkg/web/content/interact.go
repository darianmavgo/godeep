package content

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"image"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"godeep/board/clock"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
)

// FormSubmission describes an HTTP POST (or non-GET) form submission produced
// by clicking a submit control or pressing Enter inside an input.
type FormSubmission struct {
	URL         string
	Method      string
	ContentType string
	Body        []byte
	Mixed       []byte // see fetch.Request
	Referrer    string
	Origin      string
	From        Referral
	InPlace     bool // the answer takes the place of the page in the history
}

// ClickResult describes the outcome of a user click or key action on a Page.
type ClickResult struct {
	Handled  bool
	Changed  bool
	Focus    *dom.Node
	Blur     bool
	Navigate string
	From     Referral // of Navigate
	ScrollTo *float64
	Post     *FormSubmission
	Default  bool         // the page leaves the key to the window, which may scroll
	Menu     *ContextMenu // the browser's own menu is to open for this
}

// KeyInputEvent describes a keyboard action routed to a focused DOM element.
type KeyInputEvent struct {
	Text  string
	Key   string // "Backspace", "Delete", "Enter", "Tab", "Escape", ..., or "SelectAll", "Cut", "Undo" and "Redo"
	Shift bool
	Word  bool // Ctrl: by whole words, and to the start and the end of the text
	Paste bool // Text comes from the clipboard
	Again bool // the key is held down

	Held   Held       // the keys that are down with it, if the window knows
	Name   string     // what events call the key, if not what Key or Text says
	Down   bool       // KeyUp follows
	Told   bool       // the page has heard of the key: only do what it does
	Typed  bool       // the page has heard of the key, but not of what it types
	Client *ClientKey // of one that isn't from a keyboard
}

// ClientKey is what the events of a key say if a client of the developer tools sends it.
type ClientKey struct {
	Key      string `json:"key"`
	Code     string `json:"code"`
	KeyCode  int    `json:"keyCode"`
	Location int    `json:"location"`
	Char     int    `json:"char"` // the first character it types, or 0
}

// Happens has the events of what the user does from now on in p and its frames say that
// it was at that time; the zero time ends that.
func (p *Page) Happens(at time.Time) {
	if p.Runtime != nil {
		p.Runtime.Happened = at
	}
	p.Frames(func(_ *dom.Node, sub *Page) { sub.Happens(at) })
}

// keyOf sets what the events of ev tell, until the func it gives is called.
func (p *Page) keyOf(ev KeyInputEvent) func() {
	was := p.key
	p.key = keyNow{held: ev.Held, name: ev.Name, again: ev.Again, told: ev.Told, typed: ev.Typed, client: ev.Client}
	if ev.Held == (Held{}) {
		p.key.held = Held{Shift: ev.Shift, Ctrl: ev.Word || ev.Paste || commandKeys[ev.Key] != ""}
	}
	return func() { p.key = was }
}

type keyNow struct {
	held               Held
	name               string
	again, told, typed bool
	client             *ClientKey
}

// OutlineItem is a heading or link extracted from a Page for a browser sidebar.
type OutlineItem struct {
	Level int    // 1..4 for headings, 0 for links
	Text  string // visible label
	Href  string // resolved URL for links
	Node  *dom.Node
}

// Request is the request that sends the form.
func (sub FormSubmission) Request() fetch.Request {
	method := strings.ToUpper(strings.TrimSpace(sub.Method))
	if method == "" {
		method = http.MethodPost
	}
	hdr := http.Header{}
	if sub.ContentType != "" {
		hdr.Set("Content-Type", sub.ContentType)
	}
	if method == http.MethodPost {
		hdr.Set("Cache-Control", "max-age=0") // as Chromium sends a form
	}
	origin := strings.TrimSpace(sub.Origin)
	if origin == "" && sub.Referrer != "" {
		origin = originOfURL(sub.Referrer)
	}
	if origin != "" && method != http.MethodGet && method != http.MethodHead {
		said := origin
		if sub.Referrer == "" { // the page doesn't say where it is
			said = "null"
		}
		hdr.Set("Origin", said)
	}
	return fetch.Request{
		Method:          method,
		URL:             sub.URL,
		Header:          hdr,
		Body:            sub.Body,
		Mixed:           sub.Mixed,
		Referrer:        sub.Referrer,
		InitiatorOrigin: origin,
		Mode:            "navigate",
		Dest:            "document",
		Unasked:         sub.From.Alone,
	}
}

// LoadFormPost submits sub through opt.Fetcher and loads the response HTML as
// a live Page.
func LoadFormPost(ctx context.Context, sub FormSubmission, opt Options) (*Page, error) {
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	req := sub.Request()
	start := time.Now()
	load := ctx
	if opt.Load != nil {
		load = opt.Load
	}
	res, err := f.Do(fetch.WithScreen(load, opt.screen()), req)
	dur := time.Since(start)
	var se *fetch.StatusError
	if err != nil && !(errors.As(err, &se) && res != nil && len(res.Body) > 0) {
		return nil, err
	}
	finalURL := sub.URL
	if res.URL != "" {
		finalURL = res.URL
	}
	opt.Fetcher = f
	if opt.ReferrerPolicy == "" && res.Header != nil {
		opt.ReferrerPolicy = res.Header.Get("Referrer-Policy")
	}
	opt.Referrer = sub.Referrer
	markup := opt.ShowAnswer(res.Header, finalURL, res.Body)
	opt.Answer = res
	page, loadErr := LoadHTMLWithOptions(ctx, finalURL, markup, opt)
	if page != nil {
		status := res.StatusCode
		if status == 0 {
			status = 200
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
		}
		page.PrependNetwork(NetworkEntry{
			Kind:       "document",
			Method:     req.Method,
			URL:        finalURL,
			Status:     status,
			DurationMS: dur.Milliseconds(),
			Bytes:      len(res.Body),
			Error:      errMsg,
			ResBody:    previewText(string(res.Body), 2048),
		})
	}
	return page, loadErr
}

// SetViewport updates the page's CSS viewport dimensions.
func (p *Page) SetViewport(w, h float64) {
	if p == nil || w <= 0 || h <= 0 {
		return
	}
	if p.onDevice() {
		p.givenRoom(w, h)
		w, h = p.sizeFor(w, h)
	}
	p.setSize(w, h)
	p.tellResized()
}

// setSize is SetViewport for a page that is told later (tellResized): a frame's size can
// change in the middle of a script that asks for it. It says if the size is another.
func (p *Page) setSize(w, h float64) (other bool) {
	other = p.findDisplay()
	if other = other || math.Abs(p.viewportW-w) > 0.5 || math.Abs(p.viewportH-h) > 0.5 || (w == css.NoRoom) != (p.viewportW == css.NoRoom) || (h == css.NoRoom) != (p.viewportH == css.NoRoom); other {
		p.viewportW, p.viewportH = w, h
		p.excused()
		p.tellScreen()
		p.stylesDirty = true
		p.boxDirty = true
		p.chooseAgain()
		p.resized = true
		p.mediaIsOther()
	}
	return other
}

func (p *Page) tellResized() {
	if !p.resized {
		return
	}
	p.resized = false
	p.tellResize()
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__notifyResize")
		p.FlushCanvases()
	}
}

// SetPixelRatio tells the page how many pixels of the screen make a CSS pixel,
// which it is painted at.
func (p *Page) SetPixelRatio(r float64) {
	if p != nil && p.onDevice() && r > 0 {
		if s := p.shownAs.Load(); s != nil {
			r /= s.scale
		}
		p.emu.givenRatio = r
		if p.emu.Ratio > 0 {
			return
		}
	}
	if p == nil || r <= 0 || math.Abs(p.PixelRatio()-r) < 1e-6 {
		return
	}
	p.ratio = r
	p.tellScreen()
	p.stylesDirty, p.boxDirty = true, true
	p.chooseAgain()
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__notifyResize")
		p.FlushCanvases()
	}
}

// PixelRatio is what SetPixelRatio has set, or 1.
func (p *Page) PixelRatio() float64 {
	if p.ratio > 0 {
		return p.ratio
	}
	return 1
}

// screen is what the page's media queries ask about.
func (p *Page) screen() css.Screen {
	m := p.fetcher.Mode()
	text, fixed := m.Int("preference.webkit.webprefs.default_font_size"), m.Int("preference.webkit.webprefs.default_fixed_font_size")
	if e := p.emu.Emulation; e != nil {
		text, fixed = cmp.Or(e.TextSize, text), cmp.Or(e.FixedSize, fixed)
	}
	return css.Screen{W: p.viewportW, H: p.viewportH, WholeW: p.display.Screen.W, WholeH: p.display.Screen.H, Ratio: p.PixelRatio(), Dark: p.DarkMode(), ForceDark: p.darkens(), Inline: p, As: p.emu.media,
		Text: p.textSize(text), Fixed: p.textSize(fixed), MinText: m.Int("preference.webkit.webprefs.minimum_font_size")}
}

// LayoutBox returns the cached layout tree for width and focused, recomputing
// whenever the DOM, styles, width, or focus changed.
func (p *Page) LayoutBox(width float64, focused *dom.Node) *layout.Box {
	if p == nil || p.Doc == nil {
		return nil
	}
	if width <= 0 {
		width = DefaultViewport
	}
	p.ApplyAsyncImages()
	p.FlushCanvases()
	p.workView()
	if p.onDevice() {
		if p.boxDirty || p.stylesDirty || p.lastBox == nil {
			p.setSize(p.sizeFor(p.viewportW, p.viewportH))
		}
		width = p.viewportW
	}
	for round := range 2 { // what follows scrolling is seen where it has got to
		if p.stylesDirty || p.Styles == nil {
			p.RefreshStyles()
		}
		if p.lastBox == nil || p.boxDirty || math.Abs(p.lastWidth-width) > 0.5 || p.lastFocused != focused && !p.refocus(focused) {
			p.lastFocused = focused
			p.layoutPage(width)
		}
		if round > 0 || !p.follow() {
			break
		}
	}
	if p.sel.stale {
		p.markSelected()
	}
	if p.lights.stale {
		p.light()
	}
	if p.Runtime == nil { // Tick sees to the others
		p.lookForLazy()
	}
	return p.lastBox
}

// RenderViewport lays out p at CSS width dst.Dx()/scale and paints the scrolled
// viewport slice into dst (whose Bounds().Min.Y is scrollY*scale). It returns
// the full document extent in CSS pixels.
func (p *Page) RenderViewport(dst *image.NRGBA, scale float64, focused *dom.Node) (extentW, extentH float64) {
	if p == nil || dst == nil || dst.Bounds().Empty() {
		return 0, 0
	}
	if scale <= 0 {
		scale = 1
	}
	vw := float64(dst.Bounds().Dx()) / scale
	vh := float64(dst.Bounds().Dy()) / scale
	painted := p.traceFrame()
	p.SetPixelRatio(scale)
	p.drawnIn(vw, vh)
	box, start := p.LayoutBox(vw, focused), clock.Now()
	if box == nil {
		painted(nil, scale, start)
		return 0, 0
	}
	paint.PaintView(dst, box, scale, p.viewRect(dst.Rect, scale))
	p.see(dst, scale)
	painted(dst, scale, start)
	p.flashPaints()
	return box.Extent()
}

// ScrollViewport is RenderViewport for a dst that holds what RenderViewport
// painted when its top was at from, if only the scroll position has changed
// since. The pixels of dst are in in.
func (p *Page) ScrollViewport(dst *image.NRGBA, in *paint.Sliding, scale float64, focused *dom.Node, from int) (extentW, extentH float64) {
	was := p.lastBox
	vw := float64(dst.Bounds().Dx()) / scale
	p.SetPixelRatio(scale)
	p.drawnIn(vw, float64(dst.Bounds().Dy())/scale)
	box := p.LayoutBox(vw, focused)
	if box == nil || box != was || p.eyes() || p.viewRect(dst.Rect, scale) != dst.Rect {
		return p.RenderViewport(dst, scale, focused)
	}
	painted, start := p.traceFrame(), clock.Now()
	paint.Scroll(dst, in, box, scale, from)
	painted(dst, scale, start)
	p.flashPaints()
	return box.Extent()
}

// PaintStill paints the part of p that dst is, as it was last laid out, without
// what stays in place when the window scrolls. It reports false if p has
// changed since.
func (p *Page) PaintStill(dst *image.NRGBA, scale float64) bool {
	if p.lastBox == nil || p.boxDirty || p.stylesDirty || p.eyes() {
		return false
	}
	paint.PaintStill(dst, p.lastBox, scale)
	return true
}

// HitTest returns the deepest DOM node at CSS document coordinates (docX, docY).
func (p *Page) HitTest(docX, docY float64) *dom.Node {
	if p == nil || p.Doc == nil {
		return nil
	}
	box := p.LayoutBox(p.viewportW, p.lastFocused)
	if box == nil {
		return nil
	}
	if _, in := p.menuAt(docX, docY); in {
		return p.menu.sel
	}
	return p.traceHit(docX, docY, func() *dom.Node { return box.HitTest(docX, docY, p.view()) })
}

// HoverInfo returns the resolved link URL (if hovering an <a>) and the pointer
// cursor, a keyword of CSS other than auto, at CSS document coordinates.
func (p *Page) HoverInfo(docX, docY float64) (href, cursor string) {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.HoverInfo(x, y)
	}
	n := p.HitTest(docX, docY)
	if n != nil && n.Media != nil && n.Media.Away && layout.HasControls(n) {
		return "", "none"
	}
	if cursor = p.pictureCursor(n); cursor != "" {
		return "", cursor
	}
	if _, in := p.menuAt(docX, docY); in {
		return "", "default"
	}
	for cur := n; cur != nil; cur = cur.Above() {
		if cur.Type != dom.TypeElement {
			continue
		}
		if cur.Tag == "a" && strings.TrimSpace(cur.Get("href")) != "" && EditHost(cur) == nil {
			if abs, err := p.Resolve(cur.Get("href")); err == nil {
				href = abs
			} else {
				href = cur.Get("href")
			}
			break
		}
	}
	return href, p.cursorOf(n, docX, docY)
}

// activate does what a click on target at (docX, docY) does by itself.
func (p *Page) activate(target *dom.Node, docX, docY float64, currentFocus *dom.Node, downPrevented bool) (res ClickResult) {
	res.Handled = true
	if p.zoomPicture(target, docX, docY) {
		res.Changed = true
		return res
	}
	// Walk up to find the nearest interactive element.
	byLabel := false
	for cur := target; cur != nil; cur = cur.Above() {
		if cur.Type != dom.TypeElement {
			continue
		}
		switch cur.Tag {
		case "button", "input", "select", "textarea", "option", "optgroup":
			if css.Disabled(cur) {
				return res // the click got no further
			}
		}
		// <label> forwards activation to its associated input.
		if cur.Tag == "label" {
			if ctl := p.labelTarget(cur); ctl != nil && !byLabel {
				if css.Disabled(ctl) {
					return res
				}
				_, _, marked := p.selected()
				if marked = marked && p.selectable(target); marked && p.sel.clicks < 2 {
					return res // the mouse has selected its text
				}
				if _, _, _, _, shown := p.Rect(ctl); shown && !marked && ctl != currentFocus && takesFocus(ctl) {
					p.dispatchFocus(currentFocus, ctl)
					res.Focus, res.Changed, currentFocus = ctl, true, ctl
				}
				if p.Runtime != nil && p.JSDOM != nil {
					v, _ := p.Runtime.Call("__clickLabelled", p.JSDOM.ID(ctl))
					res.Changed = p.ConsumeDOMChanged() || res.Changed
					if p.consumePending(&res) || v == true {
						return res
					}
				}
				cur, byLabel = ctl, true
			}
		}
		if isEditableNode(cur) {
			if downPrevented && cur != currentFocus {
				// A canceled mousedown keeps focus where it was.
				return res
			}
			if cur != currentFocus {
				p.dispatchFocus(currentFocus, cur)
				res.Focus = cur
				res.Changed = true
			} else {
				res.Focus = cur
			}
			return res
		}
		if cur.Tag == "select" || cur.Tag == "option" { // the press did it, but for a label
			return res
		}
		if cur.Tag == "input" {
			t := inputType(cur)
			if t == "checkbox" || t == "radio" {
				if css.Disabled(cur) {
					return res
				}
				if p.Runtime != nil && p.JSDOM != nil {
					// The click event has changed it already.
					p.Changed()
					res.Changed = true
					p.consumePending(&res)
					return res
				}
			}
			switch t {
			case "checkbox":
				cur.SetChecked(!cur.HasAttr("checked"))
				p.Changed()
				res.Changed = true
				return res
			case "radio":
				cur.SetChecked(true)
				p.Changed()
				res.Changed = true
				return res
			case "submit", "image":
				if form := associatedForm(p.Doc, cur); form != nil {
					p.imageAt = [2]int{}
					if x, y, _, _, ok := p.Rect(cur); ok && t == "image" {
						p.imageAt = [2]int{int(max(0, docX-x-p.scrollX)), int(max(0, docY-y-p.scrollY))}
					}
					p.activateFormSubmit(form, cur, &res)
				}
				return res
			case "reset":
				if form := associatedForm(p.Doc, cur); form != nil {
					p.askReset(form)
					res.Changed = true
				}
				return res
			case "file":
				p.chooseFiles(cur)
				return res
			case "button":
				byLabel = true // a label around it isn't meant, but a link is
				continue
			case "range":
				return res
			}
		}
		if cur.Tag == "button" {
			bt := strings.ToLower(strings.TrimSpace(cur.Get("type")))
			// One that has nothing to do leaves the click to the link around it.
			if !css.Disabled(cur) && (bt == "button" || associatedForm(p.Doc, cur) == nil) && !cur.HasAttr("popovertarget") && !cur.HasAttr("commandfor") {
				byLabel = true // a label isn't meant
				continue
			}
			if bt == "" || bt == "submit" {
				if form := associatedForm(p.Doc, cur); form != nil {
					p.activateFormSubmit(form, cur, &res)
				}
			} else if bt == "reset" {
				if form := associatedForm(p.Doc, cur); form != nil {
					p.askReset(form)
					res.Changed = true
				}
			}
			return res
		}
		if cur.Tag == "summary" && p.fold(cur) {
			res.Changed = true
			p.consumePending(&res)
			return res
		}
		if cur.Tag == "a" {
			rawHref := strings.TrimSpace(cur.Get("href"))
			if rawHref == "" || EditHost(cur) != nil {
				continue
			}
			if strings.HasPrefix(rawHref, "#") {
				if y, ok := p.goToFragment(rawHref[1:], cur); ok {
					res.ScrollTo = p.showAt(y)
					p.focusFragment(rawHref[1:], currentFocus, &res)
				}
				return res
			}
			if isJavaScript(rawHref) {
				if !p.NewTab && p.elsewhere(cur, "", rawHref, nil) {
					return res
				}
				p.RunAddress(rawHref, false)
				if p.ConsumeDOMChanged() {
					res.Changed = true
				}
				p.consumePending(&res)
				return res
			}
			if abs, err := p.Resolve(rawHref); err == nil {
				// Check same-document hash jump.
				if frag, same := sameDocFragment(p.URL, abs); same {
					if y, ok := p.goToFragment(frag, cur); ok {
						res.ScrollTo = p.showAt(y)
						p.focusFragment(frag, currentFocus, &res)
					}
					return res
				}
				if p.NewTab && p.saves(cur, abs) || !p.NewTab && p.elsewhere(cur, "", abs, nil) {
					return res
				}
				if !p.NewTab && p.leads(abs, cur, nil, nil, nil) {
					res.Changed = p.ConsumeDOMChanged() || res.Changed
					p.consumePending(&res)
					return res
				}
				if p.NewTab {
					p.tellElsewhere(abs, false)
				} else {
					p.tellGoes("anchorClick", abs)
				}
				res.Navigate, res.From = abs, p.Referral(abs, cur)
				return res
			}
		}
	}
	return res
}

// fold opens or closes the details that n is the heading of.
func (p *Page) fold(n *dom.Node) bool {
	d := n.Parent
	if d == nil || d.Tag != "details" {
		return false
	}
	for _, c := range d.Children {
		if c == n {
			break
		}
		if c.Tag == "summary" {
			return false // that one is the heading
		}
	}
	if p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__foldByID", p.JSDOM.ID(n))
		p.ConsumeDOMChanged()
	} else if d.HasAttr("open") {
		d.RemoveAttr("open")
	} else {
		d.SetAttr("open", "")
		if name := d.Get("name"); name != "" {
			p.Doc.Walk(func(o *dom.Node) {
				if o != d && o.Tag == "details" && o.HasAttr("open") && o.Get("name") == name {
					o.RemoveAttr("open")
				}
			})
		}
	}
	p.Changed()
	return true
}

// tabOn moves the focus as Tab does, into frames and out of them.
func (p *Page) tabOn(focused *dom.Node, back bool, res *ClickResult) {
	next := p.nextFocusable(focused, back)
	if p.iframeDepth > 0 && (next == nil || focused == nil && back || focused != nil && p.wraps(focused, next, back)) {
		p.tabbedOut = true // the page around this one goes on
		return
	}
	if next == focused {
		return
	}
	p.ring.keys = true
	p.dispatchFocus(focused, next)
	if next != nil && layout.IsDate(next) {
		at := 0
		if back {
			at = len(p.dateEdit(next).Parts) - 1
		}
		p.toPart(next, at)
	}
	p.tabInto(next, back)
	res.Handled, res.Changed, res.Focus, res.Blur = true, true, next, next == nil
	if next != nil && next.Tag == "input" && hasCaret(next) {
		p.selectField(next)
	}
}

// tabInto has Tab, which has come to n, go on to what is first in it if it is
// a frame, or last on the way back.
func (p *Page) tabInto(n *dom.Node, back bool) {
	f := p.frames[n]
	if f == nil || f.page == nil {
		return
	}
	first := f.page.nextFocusable(nil, back)
	if first == nil {
		return
	}
	f.page.ring.keys = true
	f.page.dispatchFocus(nil, first)
	f.focus = first
	if first.Tag == "input" && hasCaret(first) {
		f.page.selectField(first)
	}
	f.page.tabInto(first, back)
	p.frameDirty = true
}

// KeyInput routes keyboard text or control keys to the focused DOM element.
func (p *Page) KeyInput(focused *dom.Node, ev KeyInputEvent) ClickResult {
	var res ClickResult
	if p == nil || p.Doc == nil {
		return res
	}
	if ev.Key != "Escape" {
		p.touched()
	}
	if p.dragging != nil { // the page hears of no keys then
		if ev.Key == "Escape" && ev.Down {
			p.CancelDrag()
		}
		res.Handled, res.Changed, res.Focus = true, true, focused
		return res
	}
	if res, took := p.keyFrame(focused, ev); took {
		if f := p.frames[focused]; f != nil && f.page != nil && f.page.tabbedOut {
			f.page.tabbedOut = false
			p.tabOn(focused, ev.Shift, &res)
		}
		return res
	}
	if ev.Key != "Escape" {
		p.usedHere()
	}
	p.keyed(ev)
	if p.player != nil && p.keyPlayerMenu(ev, &res) {
		res.Handled, res.Focus = true, focused
		return res
	}
	if ev.Key == "Escape" && p.CloseMenu() {
		res.Handled, res.Changed, res.Focus = true, true, focused
		return res
	}
	if ev.Key == "Tab" {
		p.CloseMenu()
		defer p.keyOf(ev)()
		prevented := p.dispatchKeyEvent(p.keyTarget(focused), "keydown", "Tab", "")
		res.Changed = p.ConsumeDOMChanged()
		if p.consumePending(&res) {
			return res
		}
		if prevented {
			res.Handled, res.Focus = true, focused
			return res
		}
		if p.tabDate(focused, ev.Shift) {
			res.Handled, res.Changed, res.Focus = true, true, focused
			return res
		}
		p.tabOn(focused, ev.Shift, &res)
		return res
	}
	if ev.Key == "Escape" {
		defer p.keyOf(ev)()
		return p.keyEscape(focused)
	}
	if focused == nil {
		return res
	}

	res.Handled = true
	res.Focus = focused
	defer p.keyOf(ev)()
	up := func() {
		if !ev.Down && !ev.Told {
			p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
		}
	}
	if p.keyLogins(ev, &res) {
		return res
	}
	p.endComposing()
	by := p.typesAt(ev)
	prevented := !ev.Paste && p.dispatchKeyEvent(focused, "keydown", ev.Key, ev.Text)
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	if p.consumePending(&res) {
		return res
	}
	if prevented {
		up()
		return res
	}
	if by != nil && p.typeElsewhere(*by, ev, &res) {
		return res
	}

	if keyMakesPress(ev) && p.dispatchKeyEvent(focused, "keypress", ev.Key, ev.Text) {
		// A canceled keypress suppresses the character (and Enter's action).
		up()
		p.consumePending(&res)
		return res
	}

	if ev.Paste && EditHost(focused) == nil { // which tells of it itself
		if _, stopped := p.clipEvent(focused, "paste", ev.Text); stopped {
			res.Changed = p.ConsumeDOMChanged() || res.Changed
			p.consumePending(&res)
			return res
		}
	}
	if focused.EditContext || EditHost(focused) == focused {
		p.keyArea(focused, ev, &res)
	}
	if isRange(focused) {
		p.keyRange(focused, ev, &res)
	}
	if focused.Tag == "select" {
		p.keySelect(focused, ev, &res)
	}
	if higher := ev.Key == "ArrowUp"; (higher || ev.Key == "ArrowDown") && focused.Tag == "input" && inputType(focused) == "number" {
		res.Changed = p.stepNumber(focused, higher) || res.Changed
	} else if layout.IsDate(focused) && ev.Key != "Enter" {
		p.keyDate(focused, ev, &res)
	} else if isEditableNode(focused) {
		if held := p.key.held; ev.Key == "Enter" && (held.Ctrl || held.Meta) {
			// It ends no line and sends no form: that is for scripts.
		} else if ev.Key == "Enter" && focused.Tag != "textarea" {
			if !p.dispatchInputEvent(focused, "beforeinput", "insertLineBreak", nil) {
				p.commitField(p.entered.n)
				if associatedForm(p.Doc, focused) != nil {
					p.enterForm(focused, &res)
					up()
					return res
				}
			}
		} else if ev.Key == "SelectAll" {
			p.selectField(focused)
			res.Changed = true
		} else if ev.Key == "Undo" || ev.Key == "Redo" {
			kind := map[string]string{"Undo": "historyUndo", "Redo": "historyRedo"}[ev.Key]
			if !p.dispatchInputEvent(focused, "beforeinput", kind, nil) && p.undo(focused, ev.Key == "Redo") {
				p.dispatchInputEvent(focused, "input", kind, nil)
				res.Changed = true
			}
		} else if p.keyMove(focused, ev) {
			res.Changed = true
		} else if c, ok := p.changeOf(focused, ev); !ok {
			if strings.HasPrefix(c.kind, "delete") && c.kind != "deleteByCut" { // scripts hear of it all the same
				p.dispatchInputEvent(focused, "beforeinput", c.kind, nil)
			} else if ev.Text != "" && !ev.Paste && (focused.HasAttr("readonly") || inputType(focused) == "number") {
				if !p.dispatchInputEvent(focused, "beforeinput", "insertText", &ev.Text) {
					p.composeEvent(focused, "textInput", ev.Text)
				}
			}
		} else if !p.dispatchInputEvent(focused, "beforeinput", c.kind, c.data) && !(c.kind == "insertText" && p.composeEvent(focused, "textInput", ev.Text)) {
			// beforeinput can cancel the edit; input reports it.
			p.apply(focused, c)
			p.dispatchInputEvent(focused, "input", c.kind, c.data)
			p.noteSignIn(focused)
			p.offerLogins(focused, true)
			res.Changed = true
		}
	}
	up()
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	if p.consumePending(&res) {
		return res
	}
	if res.Changed && EditHost(focused) == focused {
		p.revealCaret(&res)
	}
	return res
}

// tickBudget is how long Tick runs waiting tasks before it lets the window
// draw. One long task can still take longer.
const tickBudget = 12 * time.Millisecond

// Tick advances the page's JavaScript runtime (posted async tasks, due timers,
// and animation frames) and reports whether the page needs a repaint.
func (p *Page) Tick() (dirty bool, nextWait time.Duration, wantsFrame bool) {
	if p == nil {
		return false, 0, false
	}
	if p.emu.Emulation != nil {
		defer p.slowly()()
	}
	imgs := p.ApplyAsyncImages()
	p.drawn.pictures.stale = p.drawn.pictures.stale || imgs
	had := p.bubble != nil
	left := minWait(p.bubbleTime(), p.goOnByItself())
	imgs = imgs || had && p.bubble == nil
	left = minWait(left, p.tellLogins())
	p.lookForIcon()
	if p.Runtime == nil { // a page without scripts
		left = minWait(left, p.tellScrolled(time.Now()))
		p.moving.stale = p.moving.stale || imgs
		left = minWait(left, p.stepMoving())
		if p.seen.stale = p.seen.stale || imgs || p.lastBox != p.seen.box; p.trace.On() != nil {
			p.tellPainted()
		} else if s := &p.seen; p.lastBox != nil && !p.hidden { // a recording that begins later isn't told of it
			if !s.painted {
				s.first = time.Now()
			}
			s.painted, s.content, s.closed = true, true, true
		}
		if p.frameOf == nil && p.steered() {
			p.steer()
			left = minWait(left, p.steerWait())
		}
		return imgs || !p.motions.shown && p.moving.moved, left, false
	}
	p.tellResized()
	left = minWait(left, p.tellScrolled(time.Now()))
	p.follow()
	p.readMail()
	p.tellViolations()
	p.tellDownloads()
	p.tellFonts()
	p.tellPainted()
	p.tellShifts()
	p.lookForLazy()
	// Run what has arrived, but give the window its frame after tickBudget:
	// a page that loads can have seconds of tasks waiting.
	more := false
	for start := time.Now(); !more; {
		select {
		case fn := <-p.Runtime.Posted():
			p.tellDownloads() // before the load event of what came
			p.Runtime.RunPosted(fn)
			if p.Runtime == nil { // it took this page away
				return false, 0, false
			}
			more = time.Since(start) > tickBudget
		default:
			if !p.turned {
				goto drained
			}
			// A frame that loads has more to do in a moment. It loads in many small
			// steps, and this page may be busy for long before its next turn.
			p.turned = false
			select {
			case fn := <-p.Runtime.Posted():
				p.Runtime.RunPosted(fn)
				more = time.Since(start) > tickBudget
			case <-time.After(2 * time.Millisecond):
				goto drained
			}
		}
	}
drained:
	p.lookUnder()
	wf := !p.hidden && p.Runtime.WantsFrame()
	if !p.frozen {
		p.Runtime.Tick(wf)
	}
	p.loadWebFonts() // what scripts drew on canvases may need some
	if title, _ := p.Doc.Title(); title != "" && title != p.Title {
		if p.Title = title; p.win != nil {
			p.win.titled(p)
		}
	}
	p.stepMotions()
	framesDirty, framesWait, framesWant := p.tickFrames()
	playing := p.tickMedia()
	movingWait := p.stepMoving()
	dirty = p.takeDirty() || imgs || framesDirty
	if framesDirty {
		p.noteDirty("frame")
	} else if imgs {
		p.noteDirty("imgs")
	}
	p.logins.look = p.logins.look || dirty
	if dirty {
		_, _ = p.Runtime.Call("__scheduleObserverCheck")
	}
	p.moving.stale = p.moving.stale || dirty
	if dirty {
		p.looks.n++
	}
	p.seen.stale = p.seen.stale || dirty || p.lastBox != p.seen.box
	if p.seen.stale && p.watching() { // it is painted now, and looked at then
		nextWait = 16 * time.Millisecond
	}
	if dirty && p.lazy.waiting > 0 && !p.hidden { // something may be near the window then
		nextWait = 16 * time.Millisecond
	}
	if (dirty || p.underStale) && !p.hidden && p.pointer.known && !p.pointer.out { // or under the mouse
		nextWait = 16 * time.Millisecond
	}
	if d, ok := p.Runtime.NextTimer(); ok && !p.frozen {
		nextWait = minWait(nextWait, d)
		more = more || d == 0 // due already: the timers ran out of budget
	}
	if left > 0 && !more {
		nextWait = minWait(nextWait, left)
	}
	if framesWait > 0 && !more {
		nextWait = minWait(nextWait, framesWait)
	}
	if movingWait > 0 && !more {
		nextWait = minWait(nextWait, movingWait)
	}
	if _, d := p.inMotion(); d > 0 && !more {
		nextWait = minWait(nextWait, d)
	}
	if p.frameOf == nil && p.steered() {
		more = p.steer() || more
		nextWait = minWait(nextWait, p.steerWait())
	}
	return dirty, nextWait, more || playing || framesWant || p.Runtime.WantsFrame()
}

// Outline returns headings (h1..h4) and links (a[href]) for sidebar navigation.
func (p *Page) Outline() (headings, links []OutlineItem) {
	if p == nil || p.Doc == nil {
		return nil, nil
	}
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement {
			switch n.Tag {
			case "h1", "h2", "h3", "h4":
				txt := strings.Join(strings.Fields(n.TextContent()), " ")
				if txt != "" {
					headings = append(headings, OutlineItem{Level: int(n.Tag[1] - '0'), Text: txt, Node: n})
				}
			case "a":
				if href := strings.TrimSpace(n.Get("href")); href != "" && len(links) < 120 {
					abs, err := p.Resolve(href)
					if err != nil {
						abs = href
					}
					txt := strings.Join(strings.Fields(n.TextContent()), " ")
					if txt == "" {
						txt = abs
					}
					links = append(links, OutlineItem{Text: txt, Href: abs, Node: n})
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
	return headings, links
}

// ScrollYForNode returns the CSS Y coordinate of n in the current layout.
func (p *Page) ScrollYForNode(n *dom.Node) (float64, bool) {
	if p == nil || p.Doc == nil || n == nil {
		return 0, false
	}
	box := p.LayoutBox(p.viewportW, p.lastFocused)
	if box == nil {
		return 0, false
	}
	b := findBoxForNode(box, n)
	if b == nil {
		return 0, false
	}
	return math.Max(0, b.Y-12), true
}

func sameDocFragment(cur, next string) (string, bool) {
	u1, err1 := url.Parse(cur)
	u2, err2 := url.Parse(next)
	if err1 != nil || err2 != nil || u2.Fragment == "" {
		return "", false
	}
	frag := u2.EscapedFragment()
	u1.Fragment, u2.Fragment, u1.RawFragment, u2.RawFragment = "", "", "", ""
	if u1.String() == u2.String() {
		return frag, true
	}
	return "", false
}

func (p *Page) consumePending(res *ClickResult) bool {
	if p.PendingPost != nil {
		res.Post = p.PendingPost
		p.PendingPost = nil
		return true
	}
	if p.PendingNav != "" {
		if abs, err := p.Resolve(p.PendingNav); err == nil {
			res.Navigate = abs
		} else {
			res.Navigate = p.PendingNav
		}
		res.From = p.Referral(res.Navigate, nil)
		p.PendingNav = ""
		return true
	}
	return false
}

// pointerState is where the native mouse is: its last document position
// and the element it hovers, for movementX/Y and over/out/enter/leave.
type pointerState struct {
	x, y   float64
	cx, cy float64 // in the window
	hover  *dom.Node
	known  bool
	out    bool // the mouse has left the page
	gone   bool // what it was over was taken out of the page: hover is what that was in
}

// mouseIs notes where the mouse is.
func (p *Page) mouseIs(docX, docY float64, hover *dom.Node) {
	p.pointer = pointerState{x: docX, y: docY, cx: docX - p.scrollX, cy: docY - p.scrollY, hover: hover, known: true}
}

// overLast is what the mouse was last over. If that is gone, it is what it was
// in.
func (p *Page) overLast() *dom.Node {
	if n := p.pointer.hover; n == nil || isConnected(n) {
		return n
	}
	p.pointer.hover, p.pointer.gone = nil, true
	for _, n := range p.hovered {
		if isConnected(n) {
			p.pointer.hover = n
			break
		}
	}
	p.setHover(p.pointer.hover)
	return p.pointer.hover
}

// lookUnder sees, once the layout is another one, whether something else is
// under a mouse that rests: a player's controls that go away, or a preview
// that comes. Scripts hear of what it is over then, but not of a move. Chromium
// does so at the frame after each layout, and not for a visibility or an
// opacity.
func (p *Page) lookUnder() {
	at := &p.pointer
	if !p.underStale || p.hidden || p.boxDirty && p.lastBox == nil {
		return
	}
	p.underStale = false
	if at.known && !at.out && !p.press.held {
		if p.MouseRests(at.cx+p.scrollX, at.cy+p.scrollY) { // which has taken note of the changes: Tick is to tell of them
			p.frameDirty = true
		}
	}
}

// MouseRests is MouseMove for a mouse that hasn't moved, but the page has. It
// reports whether something else is under it now, or the page has changed.
func (p *Page) MouseRests(docX, docY float64) bool {
	if p == nil || p.Doc == nil || p.MenuOpen() || p.press.frame != nil {
		return false
	}
	target, was := p.under(docX, docY), p.overLast()
	_, f, x, y := p.frameAt(docX, docY)
	p.leaveFrame(was, f)
	if f != nil {
		f.page.Held = p.Held
		if f.page.MouseRests(x, y) {
			f.layout()
			p.frameDirty = true
		}
	}
	gone := p.pointer.gone
	if target == was && !gone {
		p.mouseIs(docX, docY, target)
		return p.ConsumeDOMChanged()
	}
	p.underNew = true
	p.setHover(target)
	changed := p.hoverPlayer(target, docX, docY)
	p.mouseIs(docX, docY, target)
	if p.Runtime != nil && p.JSDOM != nil {
		init := p.mouseInitJSON(target, docX, docY, 0, 0, 0) // the mouse is there already: no movement
		from, to := 0, 0
		if was != nil {
			from = p.JSDOM.ID(was)
		}
		if target != nil {
			to = p.JSDOM.ID(target)
		}
		_, _ = p.Runtime.Call("__interactHover", from, to, init, gone)
	}
	return p.ConsumeDOMChanged() || changed
}

// leaveFrame tells the page in the frame was, if that isn't is, that the mouse
// has left it.
func (p *Page) leaveFrame(was *dom.Node, is *frame) {
	if f := p.frames[was]; f != nil && f != is && f.page != nil && f.page.MouseLeave() {
		f.layout()
		p.frameDirty = true
	}
}

// TakeUnder reports whether something else has come under a mouse that rests
// since the last call.
func (p *Page) TakeUnder() bool {
	was := p.underNew
	p.underNew = false
	return was
}

// mouseInitJSON is the MouseEvent/PointerEvent init dictionary for a native
// pointer event at document point (docX, docY) over target, as Chrome fills
// it: client and x/y in viewport coordinates, page in document coordinates,
// offset relative to the target's border box, screen = client (the window
// is at the screen origin).
func (p *Page) mouseInitJSON(target *dom.Node, docX, docY float64, buttons, detail int, pressure float64) string {
	b, _ := json.Marshal(p.mouseInit(target, docX, docY, buttons, detail, pressure))
	return string(b)
}

func (p *Page) mouseInit(target *dom.Node, docX, docY float64, buttons, detail int, pressure float64) map[string]any {
	cx, cy := docX-p.scrollX, docY-p.scrollY
	ox, oy := cx, cy
	if target != nil {
		if x, y, _, _, ok := p.Rect(target); ok {
			ox, oy = cx-x, cy-y
			if st := p.Styles[target]; st != nil && st.Display != "inline" { // it counts from inside the border
				ox, oy = ox-st.BorderWidth[3], oy-st.BorderWidth[0]
			}
		}
	}
	mx, my := 0.0, 0.0
	if p.pointer.known {
		// Between whole positions: many small moves add up.
		mx, my = math.Floor(cx)-math.Floor(p.pointer.cx), math.Floor(cy)-math.Floor(p.pointer.cy)
	}
	sx, sy := p.onScreen(cx, cy)
	kind := p.PointerType
	if kind == "" {
		kind = "mouse"
	}
	return map[string]any{
		"bubbles": true, "cancelable": true, "composed": true,
		"clientX": cx, "clientY": cy, "x": cx, "y": cy, "pageX": docX, "pageY": docY,
		"screenX": sx, "screenY": sy, "offsetX": ox, "offsetY": oy,
		"movementX": mx, "movementY": my, "button": 0, "buttons": buttons,
		"detail": detail, "which": 1,
		"shiftKey": p.Held.Shift, "ctrlKey": p.Held.Ctrl, "altKey": p.Held.Alt, "metaKey": p.Held.Meta,
		"pointerId": 1, "pointerType": kind, "isPrimary": true, "pressure": pressure, "width": 1, "height": 1,
	}
}

// MouseMove moves the native mouse to document point (docX, docY): hover
// transitions (pointerover/enter, mouseover/enter and their out/leave pairs)
// when the element under it changes, then pointermove and mousemove, all
// trusted. It reports whether the page's DOM changed.
func (p *Page) MouseMove(docX, docY float64) bool {
	if p.Dragging() {
		return p.dragAlong(docX, docY)
	}
	if p.touches() {
		if p.Glass != nil {
			docX, docY = p.underGlass(*p.Glass)
		}
		if p.press.finger != nil {
			return p.fingersMove([]Finger{theMouse(docX, docY)})
		} else if !p.press.held {
			return false // a finger that isn't there
		}
	}
	changed := p.mouseMove(docX, docY)
	if p != nil && p.press.held && p.press.frame == nil {
		if p.press.drag && p.press.slider == nil && p.press.sized == nil && !p.press.took && !p.press.kept && p.tryDrag(docX, docY) {
			changed = true
		} else if p.press.field != nil {
			changed = p.dragField(docX, docY) || changed
		} else if p.press.sized == nil {
			changed = p.growSelect(docX, docY) || changed
		}
	}
	if p.Dragging() { // since this move
		p.dragBegun(docX, docY)
		changed = true
	}
	return changed
}

func (p *Page) mouseMove(docX, docY float64) (changed bool) {
	if p == nil || p.Doc == nil {
		return false
	}
	if p.player != nil {
		if changed, in := p.hoverPlayerMenu(docX, docY); in {
			return changed
		}
	} else if changed, in := p.hoverMenu(docX, docY); in {
		return changed
	}
	if f := p.press.frame; f != nil && f.page != nil { // all of the way is its own, also outside of it
		f.page.Held = p.Held
		if f.page.MouseMove(docX-p.press.dx, docY-p.press.dy) {
			f.layout()
			p.frameDirty = true
		}
		return p.ConsumeDOMChanged()
	}
	if !p.Held.Again && p.pointer.known && !p.pointer.out && p.pointer.x == docX && p.pointer.y == docY {
		return false
	}
	target := p.under(docX, docY)
	defer p.slide(docX)
	p.dragCorner(docX, docY)
	if target != p.overLast() {
		p.setHover(target)
		p.pointedAt(target)
	}
	if p.press.player != nil {
		p.dragPlayer(docX)
		p.mouseIs(docX, docY, target)
		p.ConsumeDOMChanged()
		return true // the page hears nothing of it
	} else if p.hoverPlayer(target, docX, docY) {
		changed = true
	}
	if p.Runtime == nil || p.JSDOM == nil {
		p.mouseIs(docX, docY, target)
		return p.ConsumeDOMChanged() || changed
	}
	_, f, x, y := p.frameAt(docX, docY)
	if p.press.held {
		f = nil // which hears nothing of a mouse that went down out here
	}
	p.leaveFrame(p.pointer.hover, f)
	if f != nil {
		f.page.Held = p.Held
	}
	if f != nil && f.page.MouseMove(x, y) {
		f.layout()
		p.frameDirty = true
	}
	buttons, pressure := 0, 0.0
	if p.press.held {
		buttons, pressure = 1, 0.5
	}
	if p.Held.Again {
		if buttons, pressure = p.Held.Buttons, 0; buttons != 0 {
			pressure = 0.5
		}
	}
	init := p.mouseInitJSON(target, docX, docY, buttons, 0, pressure)
	oldHover, gone := p.pointer.hover, p.pointer.gone
	p.mouseIs(docX, docY, target)
	if target != oldHover || gone {
		oldID, newID := 0, 0
		if oldHover != nil {
			oldID = p.JSDOM.ID(oldHover)
		}
		if target != nil {
			newID = p.JSDOM.ID(target)
		}
		_, _ = p.Runtime.Call("__interactHover", oldID, newID, p.mouseInitJSON(target, docX, docY, buttons, 0, pressure), gone) // which tells of no movement
	}
	if f == nil && target != nil && (!p.Held.Still || p.tapping) { // a tap tells of one
		_, _ = p.Runtime.Call("__interactMove", p.JSDOM.ID(target), init)
	}
	return p.ConsumeDOMChanged() || changed
}

func (p *Page) dispatchFocus(old, next *dom.Node) {
	if old != next {
		p.endComposing()
		p.focusPlayer(playerPart{})
		p.commitField(old)
		if layout.IsDate(old) || layout.IsDate(next) { // which part the keys go to shows
			p.Changed()
		}
		if f := p.frames[old]; f != nil {
			f.windowFocus(false)
		}
		if f := p.frames[next]; f != nil {
			defer f.windowFocus(true)
		}
	}
	if p.Runtime == nil || p.JSDOM == nil {
		p.userFocus()
		p.setFocusState(next)
		return
	}
	from, to := 0, 0
	if old != nil && old != next {
		from = p.JSDOM.ID(old)
	}
	if next != nil {
		to = p.JSDOM.ID(next)
	}
	_, _ = p.Runtime.Call("__moveFocus", from, to)
}

func (p *Page) dispatchSimpleEvent(target *dom.Node, typ string, bubbles bool) {
	if p.Runtime == nil || p.JSDOM == nil || target == nil {
		return
	}
	_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(target), typ, bubbles)
}

func (p *Page) dispatchKeyEvent(target *dom.Node, typ, keyName, text string) (prevented bool) {
	if p.Runtime == nil || p.JSDOM == nil || target == nil || p.key.told || p.key.typed && typ == "keydown" {
		return false
	}
	k := keyName
	if k == "" {
		k = text
	}
	if c := commandKeys[k]; c != "" {
		k = c
	}
	if p.key.name != "" {
		k = p.key.name
	}
	h := p.key.held
	// keyCode, which and code come from the key name (KeyboardEvent in the
	// events prelude).
	client := ""
	if p.key.client != nil {
		b, _ := json.Marshal(p.key.client)
		client = string(b)
	}
	v, err := p.Runtime.Call("__interactKey", p.JSDOM.ID(target), typ, k, h.Shift, h.Ctrl, p.key.again && typ != "keyup", h.Alt, h.Meta, client)
	if err != nil {
		return false
	}
	return v == true
}

// dispatchInputEvent dispatches a trusted InputEvent ("beforeinput", which
// can be canceled, or "input") with inputType and data, and reports whether
// it was canceled.
func (p *Page) dispatchInputEvent(target *dom.Node, typ, inputType string, data *string) (prevented bool) {
	return p.inputEvent(target, typ, inputType, data, false)
}

func (p *Page) inputEvent(target *dom.Node, typ, inputType string, data *string, composing bool) (prevented bool) {
	if p.Runtime == nil || p.JSDOM == nil || target == nil {
		return false
	}
	hasData := data != nil
	dataStr := ""
	if hasData {
		dataStr = *data
	}
	v, err := p.Runtime.Call("__interactInput", p.JSDOM.ID(target), typ, inputType, hasData, dataStr, typ == "beforeinput" && !composing, composing)
	if err != nil {
		return false
	}
	return v == true
}

// keyMakesPress reports whether a key makes a keypress event in Chrome:
// printable characters and Enter do, editing and navigation keys do not.
// commandKeys are the keys that, with Ctrl, do what KeyInputEvent.Key names.
var commandKeys = map[string]string{"SelectAll": "a", "Cut": "x", "Undo": "z", "Redo": "y", "Bold": "b", "Italic": "i", "Underline": "u"}

func keyMakesPress(ev KeyInputEvent) bool {
	if ev.Key == "Enter" {
		return true
	}
	return ev.Key == "" && ev.Text != "" && !ev.Paste
}

func (p *Page) activateFormSubmit(form, submitter *dom.Node, res *ClickResult) {
	p.commitField(p.entered.n)
	if p.refuse(form, submitter, res) {
		res.Changed = true
		return
	}
	if p.Runtime != nil && p.JSDOM != nil {
		fid := p.JSDOM.ID(form)
		sid := 0
		if submitter != nil {
			sid = p.JSDOM.ID(submitter)
		}
		v, err := p.Runtime.Call("__interactSubmit", fid, sid)
		if p.ConsumeDOMChanged() {
			res.Changed = true
		}
		if p.consumePending(res) {
			return
		}
		if err == nil && v == true {
			return // JS called event.preventDefault()
		}
	}
	if p.closeByForm(form, submitter) {
		res.Changed = true
		return
	}
	p.dontSend(form, nil)
	p.queueFormSubmit(form, submitter)
	p.consumePending(res)
}

func (p *Page) queueFormSubmit(form, submitter *dom.Node) {
	if form == nil {
		return
	}
	target := ""
	if submitter != nil {
		if v, ok := submitter.Attr["formtarget"]; ok {
			target = cmp.Or(strings.TrimSpace(v), "_self")
		}
	}
	p.sentForm(form)
	to, post := p.FormRequest(form, submitter)
	at := to
	if post != nil {
		at = post.URL
	}
	if isJavaScript(at) {
		if p.EnsureJS() == nil && !p.elsewhere(form, target, at, nil) {
			p.Runtime.Post(func() { p.RunAddress(at, false) })
		}
		return
	}
	switch {
	case to == "" && post == nil:
	case p.elsewhere(form, target, to, post):
	case p.leads(at, cmp.Or(submitter, form), postForm(form, post), submitter, nil):
	case post != nil:
		post.InPlace = p.inPlace()
		p.leadsAnew()
		p.PendingPost = post
		p.tellGoes("formSubmissionPost", post.URL)
	default:
		p.leadsAnew()
		p.PendingNav, p.PendingNavReplace, p.pendingBy = to, p.inPlace(), p.initiatedBy(nil)
		p.tellGoes("formSubmissionGet", to)
	}
}

// sending is a form that is about to be sent to a frame.
type sending struct{ form, frame *dom.Node }

// sendSoon sends form to a frame in a task of its own. Until then it can be sent
// again, which takes the place of this, as does another form for that frame.
func (p *Page) sendSoon(form, frame *dom.Node, send func()) {
	p.dontSend(nil, frame)
	s := &sending{form, frame}
	p.sending = append(p.sending, s)
	p.holdLoad(1) // the frame is loading from now on, as in Chromium
	p.Runtime.Post(func() {
		if i := slices.Index(p.sending, s); i >= 0 {
			p.sending = slices.Delete(p.sending, i, i+1)
			defer p.holdLoad(-1)
			send()
		}
	})
}

// dontSend forgets what was to be sent from form, or to frame.
func (p *Page) dontSend(form, frame *dom.Node) {
	n := len(p.sending)
	p.sending = slices.DeleteFunc(p.sending, func(s *sending) bool { return form != nil && s.form == form || frame != nil && s.frame == frame })
	if n -= len(p.sending); n > 0 {
		p.Runtime.Post(func() { p.holdLoad(-n) })
	}
}

// postForm is form if it is sent with post, which a navigate event shows.
func postForm(form *dom.Node, post *FormSubmission) *dom.Node {
	if post == nil {
		return nil
	}
	return form
}

// askReset resets form unless a script of the page prevents it.
func (p *Page) askReset(form *dom.Node) {
	if p.Runtime == nil || p.JSDOM == nil {
		p.resetForm(form)
		return
	}
	_, _ = p.Runtime.Call("__resetForm", p.JSDOM.ID(form))
}

// resetForm gives the controls of form what the markup says.
func (p *Page) resetForm(form *dom.Node) {
	top := form
	for top.Parent != nil {
		top = top.Parent
	}
	var chosen []*dom.Node
	top.Walk(func(n *dom.Node) {
		switch {
		case n.Type != dom.TypeElement || forms.Form(n) != form:
		case n.Tag == "select":
			n.ResetOptions()
			chosen = append(chosen, n)
		case n.Tag == "input" || n.Tag == "textarea":
			n.ResetLive()
		}
	})
	p.closeBubble()
	p.Changed()
	for _, n := range chosen {
		p.showChosen(n)
	}
}

// showChosen has the selectedcontents of a select show what is chosen now.
func (p *Page) showChosen(sel *dom.Node) {
	if p.Runtime != nil && p.JSDOM != nil && p.JSDOM.Shows() {
		_, _ = p.Runtime.Call("__chosen", p.JSDOM.ID(sel))
	}
}

func (p *Page) labelTarget(label *dom.Node) *dom.Node {
	if forID := strings.TrimSpace(label.Get("for")); forID != "" && p.Doc != nil {
		return label.Root().ByID(forID)
	}
	var found *dom.Node
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil || found != nil {
			return
		}
		if n.Type == dom.TypeElement && (n.Tag == "input" || n.Tag == "textarea" || n.Tag == "select" || n.Tag == "button" || n.IsField()) {
			found = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(label)
	return found
}

func (p *Page) nextFocusable(cur *dom.Node, reverse bool) *dom.Node {
	list := p.focusables(cur)
	if len(list) == 0 {
		return nil
	}
	idx := slices.Index(list, cur)
	if reverse {
		if idx <= 0 {
			return list[len(list)-1]
		}
		return list[idx-1]
	}
	return list[(idx+1)%len(list)]
}

// wraps reports whether Tab goes from cur to next by way of the end of the
// page, or back by way of its beginning.
func (p *Page) wraps(cur, next *dom.Node, back bool) bool {
	list := p.focusables(cur)
	a, b := slices.Index(list, cur), slices.Index(list, next)
	return back && b >= a || !back && b <= a
}

func originOfURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return ""
	}
	return scheme + "://" + u.Host
}

func associatedForm(doc, n *dom.Node) *dom.Node {
	if n == nil {
		return nil
	}
	if n.Tag == "form" && n.NS == "" {
		return n
	}
	return n.Form()
}

func enclosingForm(n *dom.Node) *dom.Node {
	for cur := n; cur != nil; cur = cur.Parent {
		if cur.Type == dom.TypeElement && cur.Tag == "form" {
			return cur
		}
	}
	return nil
}

func inputType(n *dom.Node) string {
	return forms.Type(n)
}

func isEditableNode(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement || forms.Disabled(n) {
		return false
	}
	if n.Tag == "textarea" {
		return true
	}
	if n.Tag != "input" {
		return false
	}
	switch inputType(n) {
	case "checkbox", "radio", "submit", "button", "reset", "hidden", "image", "file", "range", "color":
		return false
	}
	return true
}

func nodeValue(n *dom.Node) string {
	if n == nil {
		return ""
	}
	if n.Tag == "textarea" {
		return n.AreaText()
	}
	return n.Get("value")
}

func setNodeValue(n *dom.Node, v string) {
	if n == nil {
		return
	}
	n.SetLive("value", v, true)
}
