package content

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/forms"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/paint"
)

// FormSubmission describes an HTTP POST (or non-GET) form submission produced
// by clicking a submit control or pressing Enter inside an input.
type FormSubmission struct {
	URL         string
	Method      string
	ContentType string
	Body        []byte
	Referrer    string
	Origin      string
}

// ClickResult describes the outcome of a user click or key action on a Page.
type ClickResult struct {
	Handled  bool
	Changed  bool
	Focus    *dom.Node
	Blur     bool
	Navigate string
	ScrollTo *float64
	Post     *FormSubmission
	Default  bool // the page leaves the key to the window, which may scroll
}

// KeyInputEvent describes a keyboard action routed to a focused DOM element.
type KeyInputEvent struct {
	Text  string
	Key   string // "Backspace", "Delete", "Enter", "Tab", "Escape", ..., or "SelectAll", "Cut", "Undo" and "Redo"
	Shift bool
	Word  bool // Ctrl: by whole words, and to the start and the end of the text
	Paste bool // Text comes from the clipboard
	Again bool // the key is held down
}

// OutlineItem is a heading or link extracted from a Page for a browser sidebar.
type OutlineItem struct {
	Level int    // 1..4 for headings, 0 for links
	Text  string // visible label
	Href  string // resolved URL for links
	Node  *dom.Node
}

// LoadFormPost submits sub through opt.Fetcher and loads the response HTML as
// a live Page.
func LoadFormPost(ctx context.Context, sub FormSubmission, opt Options) (*Page, error) {
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	method := strings.ToUpper(strings.TrimSpace(sub.Method))
	if method == "" {
		method = http.MethodPost
	}
	hdr := http.Header{}
	if sub.ContentType != "" {
		hdr.Set("Content-Type", sub.ContentType)
	}
	origin := strings.TrimSpace(sub.Origin)
	if origin == "" && sub.Referrer != "" {
		origin = originOfURL(sub.Referrer)
	}
	if origin != "" && method != http.MethodGet && method != http.MethodHead {
		hdr.Set("Origin", origin)
	}
	start := time.Now()
	load := ctx
	if opt.Load != nil {
		load = opt.Load
	}
	res, err := f.Do(load, fetch.Request{
		Method:          method,
		URL:             sub.URL,
		Header:          hdr,
		Body:            sub.Body,
		Referrer:        sub.Referrer,
		InitiatorOrigin: origin,
		Mode:            "navigate",
		Dest:            "document",
	})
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
	if _, own := Markup(res.Header.Get("Content-Type"), finalURL, res.Body); !own {
		opt.Header = res.Header // its rules aren't for GoFar's own way to show a file
	}
	if opt.ReferrerPolicy == "" && res.Header != nil {
		opt.ReferrerPolicy = res.Header.Get("Referrer-Policy")
	}
	page, loadErr := LoadHTMLWithOptions(ctx, finalURL, documentMarkup(res.Header, finalURL, res.Body), opt)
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
			Method:     method,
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
	if math.Abs(p.viewportW-w) > 0.5 || math.Abs(p.viewportH-h) > 0.5 {
		p.viewportW, p.viewportH = w, h
		css.SetViewport(w, h)
		p.stylesDirty = true
		p.boxDirty = true
		p.chooseAgain()
		if p.Runtime != nil {
			_, _ = p.Runtime.Call("__notifyResize")
			p.FlushCanvases()
		}
	}
}

// SetPixelRatio tells the page how many pixels of the screen make a CSS pixel,
// which it is painted at.
func (p *Page) SetPixelRatio(r float64) {
	if p == nil || r <= 0 || math.Abs(p.PixelRatio()-r) < 1e-6 {
		return
	}
	p.ratio = r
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
	return css.Screen{W: p.viewportW, H: p.viewportH, Ratio: p.PixelRatio(), Dark: p.DarkMode()}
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
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	if p.lastBox == nil || p.boxDirty || math.Abs(p.lastWidth-width) > 0.5 || p.lastFocused != focused {
		p.lastFocused = focused
		p.layoutPage(width)
	}
	if p.sel.stale {
		p.markSelected()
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
	p.SetPixelRatio(scale)
	p.SetViewport(vw, vh)
	box := p.LayoutBox(vw, focused)
	if box == nil {
		return 0, 0
	}
	paint.PaintScaled(dst, box, scale)
	return box.Extent()
}

// ScrollViewport is RenderViewport for a dst that holds what RenderViewport
// painted when its top was at from, if only the scroll position has changed
// since. The pixels of dst are in in.
func (p *Page) ScrollViewport(dst *image.NRGBA, in *paint.Sliding, scale float64, focused *dom.Node, from int) (extentW, extentH float64) {
	was := p.lastBox
	vw := float64(dst.Bounds().Dx()) / scale
	p.SetPixelRatio(scale)
	p.SetViewport(vw, float64(dst.Bounds().Dy())/scale)
	box := p.LayoutBox(vw, focused)
	if box == nil || box != was {
		return p.RenderViewport(dst, scale, focused)
	}
	paint.Scroll(dst, in, box, scale, from)
	return box.Extent()
}

// PaintStill paints the part of p that dst is, as it was last laid out, without
// what stays in place when the window scrolls. It reports false if p has
// changed since.
func (p *Page) PaintStill(dst *image.NRGBA, scale float64) bool {
	if p.lastBox == nil || p.boxDirty || p.stylesDirty {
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
	return box.HitTest(docX, docY, p.view())
}

// HoverInfo returns the resolved link URL (if hovering an <a>) and the pointer
// cursor kind ("default", "pointer", or "text") at CSS document coordinates.
func (p *Page) HoverInfo(docX, docY float64) (href, cursor string) {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.HoverInfo(x, y)
	}
	n := p.HitTest(docX, docY)
	cursor = "default"
	if _, in := p.menuAt(docX, docY); in {
		return "", cursor
	}
	for cur := n; cur != nil; cur = cur.Up() {
		if cur.Type != dom.TypeElement {
			continue
		}
		if cur.Tag == "a" && strings.TrimSpace(cur.Get("href")) != "" && EditHost(cur) == nil {
			if abs, err := p.Resolve(cur.Get("href")); err == nil {
				href = abs
			} else {
				href = cur.Get("href")
			}
			return href, "pointer"
		}
		if isEditableNode(cur) || cursor == "default" && cur.Type == dom.TypeElement && EditHost(cur) == cur {
			return "", "text"
		}
		if isClickableControl(cur) {
			cursor = "pointer"
		}
	}
	if cursor == "default" && (p.Selecting() || p.overText(n, docX, docY)) {
		cursor = "text"
	}
	return href, cursor
}

// activate does what a click on target at (docX, docY) does by itself.
func (p *Page) activate(target *dom.Node, docX, docY float64, currentFocus *dom.Node, downPrevented bool) (res ClickResult) {
	res.Handled = true
	// Walk up to find the nearest interactive element.
	byLabel := false
	for cur := target; cur != nil; cur = cur.Up() {
		if cur.Type != dom.TypeElement {
			continue
		}
		// <label> forwards activation to its associated input.
		if cur.Tag == "label" {
			if ctl := p.labelTarget(cur); ctl != nil {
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
			if byLabel && !disabledField(cur) && cur != currentFocus {
				p.dispatchFocus(currentFocus, cur)
				res.Focus, res.Changed = cur, true
			}
			return res
		}
		if cur.Tag == "input" {
			t := inputType(cur)
			if t == "checkbox" || t == "radio" {
				if disabledField(cur) {
					return res
				}
				if byLabel && cur != currentFocus {
					p.dispatchFocus(currentFocus, cur)
					res.Focus = cur
				}
				if p.Runtime != nil && p.JSDOM != nil {
					// The click event has changed it already. A label sends
					// its control a click of its own.
					if byLabel {
						_, _ = p.Runtime.Call("__clickByID", p.JSDOM.ID(cur))
						p.ConsumeDOMChanged()
					}
					p.Changed()
					res.Changed = true
					p.consumePending(&res)
					return res
				}
			}
			switch t {
			case "checkbox":
				if cur.HasAttr("checked") {
					cur.SetLive("checked", "", false)
				} else {
					cur.SetLive("checked", "", true)
				}
				p.Changed()
				res.Changed = true
				return res
			case "radio":
				p.selectRadio(cur)
				p.Changed()
				res.Changed = true
				return res
			case "submit":
				if form := associatedForm(p.Doc, cur); form != nil {
					p.activateFormSubmit(form, cur, &res)
				}
				return res
			case "reset":
				if form := associatedForm(p.Doc, cur); form != nil {
					p.askReset(form)
					res.Changed = true
				}
				return res
			case "button", "range":
				return res
			}
		}
		if cur.Tag == "button" {
			bt := strings.ToLower(strings.TrimSpace(cur.Get("type")))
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
		if cur.Tag == "a" {
			rawHref := strings.TrimSpace(cur.Get("href"))
			if rawHref == "" || EditHost(cur) != nil {
				continue
			}
			if strings.HasPrefix(rawHref, "#") {
				if y, ok := p.goToFragment(rawHref[1:]); ok {
					res.ScrollTo = &y
				}
				return res
			}
			if strings.HasPrefix(strings.ToLower(rawHref), "javascript:") {
				code := strings.TrimSpace(rawHref[len("javascript:"):])
				if code != "" && !p.noJS && p.inlineAllowed(nil, "script-src-elem", code) && p.EnsureJS() == nil {
					_ = p.Eval(code, "javascript:")
					if p.ConsumeDOMChanged() {
						res.Changed = true
					}
					p.consumePending(&res)
				}
				return res
			}
			if abs, err := p.Resolve(rawHref); err == nil {
				// Check same-document hash jump.
				if frag, same := sameDocFragment(p.URL, abs); same {
					if y, ok := p.goToFragment(frag); ok {
						res.ScrollTo = &y
						return res
					}
				}
				if !p.NewTab && p.elsewhere(cur, "", abs, nil) {
					return res
				}
				res.Navigate = abs
				return res
			}
		}
	}
	return res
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
	if res, took := p.keyFrame(focused, ev); took {
		return res
	}
	if ev.Key == "Escape" && p.CloseMenu() {
		res.Handled, res.Changed, res.Focus = true, true, focused
		return res
	}
	if ev.Key == "Tab" {
		p.CloseMenu()
		p.keyShift, p.keyAgain = ev.Shift, ev.Again
		defer func() { p.keyShift, p.keyAgain = false, false }()
		prevented := p.dispatchKeyEvent(p.keyTarget(focused), "keydown", "Tab", "")
		res.Changed = p.ConsumeDOMChanged()
		if p.consumePending(&res) {
			return res
		}
		if prevented {
			res.Handled, res.Focus = true, focused
			return res
		}
		next := p.nextFocusable(focused, ev.Shift)
		if next != focused {
			p.keyFocus = true
			p.dispatchFocus(focused, next)
			res.Focus = next
			if next == nil {
				res.Blur = true
			} else if next.Tag == "input" && hasCaret(next) {
				p.selectField(next)
			}
			res.Handled = true
			res.Changed = true
		}
		return res
	}
	if ev.Key == "Escape" {
		return p.keyEscape(focused)
	}
	if focused == nil {
		return res
	}

	res.Handled = true
	res.Focus = focused
	p.keyShift, p.keyCtrl = ev.Shift, ev.Word || ev.Paste || commandKeys[ev.Key] != ""
	defer func() { p.keyShift, p.keyCtrl = false, false }()
	prevented := !ev.Paste && p.dispatchKeyEvent(focused, "keydown", ev.Key, ev.Text)
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	if p.consumePending(&res) {
		return res
	}
	if prevented {
		p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
		return res
	}

	if keyMakesPress(ev) && p.dispatchKeyEvent(focused, "keypress", ev.Key, ev.Text) {
		// A canceled keypress suppresses the character (and Enter's action).
		p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
		p.consumePending(&res)
		return res
	}

	if EditHost(focused) == focused {
		p.keyArea(focused, ev, &res)
	}
	if isRange(focused) {
		p.keyRange(focused, ev, &res)
	}
	if focused.Tag == "select" {
		p.keySelect(focused, ev, &res)
	}
	if isEditableNode(focused) {
		if ev.Key == "Enter" && focused.Tag != "textarea" {
			if form := associatedForm(p.Doc, focused); form != nil {
				p.enterForm(focused, &res)
				p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
				return res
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
		} else if c, ok := p.changeOf(focused, ev); ok && !p.dispatchInputEvent(focused, "beforeinput", c.kind, c.data) {
			// beforeinput can cancel the edit; input reports it.
			p.apply(focused, c)
			p.dispatchInputEvent(focused, "input", c.kind, c.data)
			res.Changed = true
		}
	}
	p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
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
	imgs := p.ApplyAsyncImages()
	had := p.bubble != nil
	left := p.bubbleTime()
	imgs = imgs || had && p.bubble == nil
	if p.Runtime == nil {
		return imgs, left, false
	}
	if p.scrollY != p.tickScrollY {
		p.tickScrollY = p.scrollY
		_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(p.Doc), "scroll", true)
		_, _ = p.Runtime.Call("__scheduleObserverCheck")
	}
	p.tellScrolled()
	p.readMail()
	p.tellViolations()
	// Run what has arrived, but give the window its frame after tickBudget:
	// a page that loads can have seconds of tasks waiting.
	more := false
	for start := time.Now(); !more; {
		select {
		case fn := <-p.Runtime.Posted():
			p.Runtime.RunPosted(fn)
			more = time.Since(start) > tickBudget
		default:
			goto drained
		}
	}
drained:
	wf := !p.hidden && p.Runtime.WantsFrame()
	p.Runtime.Tick(wf)
	if title, _ := p.Doc.Title(); title != "" {
		p.Title = title
	}
	p.stepMotions()
	framesDirty, framesWait, framesWant := p.tickFrames()
	playing := p.tickMedia()
	dirty = p.takeDirty() || imgs || framesDirty
	if d, ok := p.Runtime.NextTimer(); ok {
		nextWait = d
		more = more || d == 0 // due already: the timers ran out of budget
	}
	if left > 0 && !more {
		nextWait = minWait(nextWait, left)
	}
	if framesWait > 0 && !more {
		nextWait = minWait(nextWait, framesWait)
	}
	if _, d := p.inMotion(); d > 0 && !more {
		nextWait = minWait(nextWait, d)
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
		p.PendingNav = ""
		return true
	}
	return false
}

// pointerState is where the native mouse is: its last document position
// and the element it hovers, for movementX/Y and over/out/enter/leave.
type pointerState struct {
	x, y  float64
	hover *dom.Node
	known bool
}

// mouseInitJSON is the MouseEvent/PointerEvent init dictionary for a native
// pointer event at document point (docX, docY) over target, as Chrome fills
// it: client and x/y in viewport coordinates, page in document coordinates,
// offset relative to the target's border box, screen = client (the window
// is at the screen origin).
func (p *Page) mouseInitJSON(target *dom.Node, docX, docY float64, buttons, detail int, pressure float64) string {
	cx, cy := docX-p.scrollX, docY-p.scrollY
	ox, oy := cx, cy
	if target != nil {
		if x, y, _, _, ok := p.Rect(target); ok {
			ox, oy = cx-x, cy-y
		}
	}
	mx, my := 0.0, 0.0
	if p.pointer.known {
		// Between whole positions: many small moves add up.
		mx, my = math.Floor(docX)-math.Floor(p.pointer.x), math.Floor(docY)-math.Floor(p.pointer.y)
	}
	m := map[string]any{
		"bubbles": true, "cancelable": true, "composed": true,
		"clientX": cx, "clientY": cy, "x": cx, "y": cy, "pageX": docX, "pageY": docY,
		"screenX": cx, "screenY": cy, "offsetX": ox, "offsetY": oy,
		"movementX": mx, "movementY": my, "button": 0, "buttons": buttons,
		"detail": detail, "which": 1,
		"pointerId": 1, "pointerType": "mouse", "isPrimary": true, "pressure": pressure, "width": 1, "height": 1,
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// MouseMove moves the native mouse to document point (docX, docY): hover
// transitions (pointerover/enter, mouseover/enter and their out/leave pairs)
// when the element under it changes, then pointermove and mousemove, all
// trusted. It reports whether the page's DOM changed.
func (p *Page) MouseMove(docX, docY float64) bool {
	changed := p.mouseMove(docX, docY)
	if p != nil && p.press.held && p.press.frame == nil {
		if p.press.field != nil {
			changed = p.dragField(docX, docY) || changed
		} else {
			changed = p.growSelect(docX, docY) || changed
		}
	}
	return changed
}

func (p *Page) mouseMove(docX, docY float64) bool {
	if p == nil || p.Doc == nil {
		return false
	}
	if changed, in := p.hoverMenu(docX, docY); in {
		return changed
	}
	if f := p.press.frame; f != nil && f.page != nil { // all of the way is its own, also outside of it
		if f.page.MouseMove(docX-p.press.dx, docY-p.press.dy) {
			f.layout()
			p.frameDirty = true
		}
		return p.ConsumeDOMChanged()
	}
	if p.pointer.known && p.pointer.x == docX && p.pointer.y == docY {
		return false
	}
	target := p.under(docX, docY)
	defer p.slide(docX)
	if target != p.pointer.hover {
		p.setHover(target)
	}
	if p.Runtime == nil || p.JSDOM == nil {
		p.pointer = pointerState{x: docX, y: docY, hover: target, known: true}
		return p.ConsumeDOMChanged()
	}
	if _, f, x, y := p.frameAt(docX, docY); f != nil && f.page.MouseMove(x, y) {
		f.layout()
		p.frameDirty = true
	}
	buttons, pressure := 0, 0.0
	if p.press.held {
		buttons, pressure = 1, 0.5
	}
	init := p.mouseInitJSON(target, docX, docY, buttons, 0, pressure)
	oldHover := p.pointer.hover
	p.pointer = pointerState{x: docX, y: docY, hover: target, known: true}
	if target != oldHover {
		oldID, newID := 0, 0
		if oldHover != nil {
			oldID = p.JSDOM.ID(oldHover)
		}
		if target != nil {
			newID = p.JSDOM.ID(target)
		}
		_, _ = p.Runtime.Call("__interactHover", oldID, newID, init)
	}
	if target != nil {
		_, _ = p.Runtime.Call("__interactMove", p.JSDOM.ID(target), init)
	}
	return p.ConsumeDOMChanged()
}

func (p *Page) dispatchFocus(old, next *dom.Node) {
	if old != next {
		p.commitField(old)
	}
	if p.Runtime == nil || p.JSDOM == nil {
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
	if p.Runtime == nil || p.JSDOM == nil || target == nil {
		return false
	}
	k := keyName
	if k == "" {
		k = text
	}
	if c := commandKeys[k]; c != "" {
		k = c
	}
	// keyCode, which and code come from the key name (KeyboardEvent in the
	// events prelude).
	v, err := p.Runtime.Call("__interactKey", p.JSDOM.ID(target), typ, k, p.keyShift, p.keyCtrl, p.keyAgain && typ != "keyup")
	if err != nil {
		return false
	}
	return v == true
}

// dispatchInputEvent dispatches a trusted InputEvent ("beforeinput", which
// can be canceled, or "input") with inputType and data, and reports whether
// it was canceled.
func (p *Page) dispatchInputEvent(target *dom.Node, typ, inputType string, data *string) (prevented bool) {
	if p.Runtime == nil || p.JSDOM == nil || target == nil {
		return false
	}
	hasData := data != nil
	dataStr := ""
	if hasData {
		dataStr = *data
	}
	v, err := p.Runtime.Call("__interactInput", p.JSDOM.ID(target), typ, inputType, hasData, dataStr, typ == "beforeinput")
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
	p.queueFormSubmit(form, submitter)
	p.consumePending(res)
}

func (p *Page) queueFormSubmit(form, submitter *dom.Node) {
	if form == nil {
		return
	}
	action := ""
	if submitter != nil {
		action = strings.TrimSpace(submitter.Get("formaction"))
	}
	if action == "" {
		action = strings.TrimSpace(form.Get("action"))
	}
	if action == "" {
		action = p.URL
	}
	abs, err := p.Resolve(action)
	if err != nil {
		return
	}
	if to, err := url.Parse(abs); err == nil {
		if p.csp.Upgrades() {
			to = fetch.Upgraded(to)
			abs = to.String()
		}
		if p.allowed(p.csp, fetch.CSPUse{Directive: "form-action", URL: to}) != nil {
			return
		}
	}
	target := ""
	if submitter != nil {
		target = submitter.Get("formtarget")
	}
	method := ""
	if submitter != nil {
		method = strings.ToUpper(strings.TrimSpace(submitter.Get("formmethod")))
	}
	if method == "" {
		method = strings.ToUpper(strings.TrimSpace(form.Get("method")))
	}
	if method == "" {
		method = http.MethodGet
	}
	enctype := ""
	if submitter != nil {
		enctype = strings.ToLower(strings.TrimSpace(submitter.Get("formenctype")))
	}
	if enctype == "" {
		enctype = strings.ToLower(strings.TrimSpace(form.Get("enctype")))
	}
	vals := p.collectFormValues(form, submitter)
	ref := p.URL
	origin := originOfURL(ref)
	if method == http.MethodPost {
		switch enctype {
		case "text/plain":
			var b strings.Builder
			for k, vs := range vals {
				for _, v := range vs {
					b.WriteString(k)
					b.WriteByte('=')
					b.WriteString(v)
					b.WriteString("\r\n")
				}
			}
			p.PendingPost = &FormSubmission{
				URL:         abs,
				Method:      http.MethodPost,
				ContentType: "text/plain",
				Body:        []byte(b.String()),
				Referrer:    ref,
				Origin:      origin,
			}
		case "multipart/form-data":
			const boundary = "----GoDeepFormSubmitBoundary"
			var b strings.Builder
			for k, vs := range vals {
				for _, v := range vs {
					b.WriteString("--" + boundary + "\r\n")
					b.WriteString(`Content-Disposition: form-data; name="` + strings.ReplaceAll(k, `"`, "%22") + "\"\r\n\r\n")
					b.WriteString(v)
					b.WriteString("\r\n")
				}
			}
			b.WriteString("--" + boundary + "--\r\n")
			p.PendingPost = &FormSubmission{
				URL:         abs,
				Method:      http.MethodPost,
				ContentType: "multipart/form-data; boundary=" + boundary,
				Body:        []byte(b.String()),
				Referrer:    ref,
				Origin:      origin,
			}
		default:
			p.PendingPost = &FormSubmission{
				URL:         abs,
				Method:      http.MethodPost,
				ContentType: "application/x-www-form-urlencoded",
				Body:        []byte(vals.Encode()),
				Referrer:    ref,
				Origin:      origin,
			}
		}
		if p.elsewhere(form, target, "", p.PendingPost) {
			p.PendingPost = nil
		}
		return
	}
	u, err := url.Parse(abs)
	if err != nil {
		return
	}
	u.RawQuery = vals.Encode()
	if !p.elsewhere(form, target, u.String(), nil) {
		p.PendingNav = u.String()
	}
}

func (p *Page) collectFormValues(form, submitter *dom.Node) url.Values {
	vals := url.Values{}
	root := form
	var doc *dom.Node
	if p != nil && p.Doc != nil {
		doc = p.Doc
		root = p.Doc
	}
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement && !n.HasAttr("disabled") {
			switch n.Tag {
			case "input", "textarea", "button", "select":
				if associatedForm(doc, n) != form {
					break
				}
				name := n.Get("name")
				switch n.Tag {
				case "input":
					t := inputType(n)
					switch t {
					case "checkbox", "radio":
						checked := n.HasAttr("checked")
						if name != "" && checked {
							v := n.Get("value")
							if v == "" {
								v = "on"
							}
							vals.Add(name, v)
						}
					case "submit":
						if name != "" && n == submitter {
							v := n.Get("value")
							vals.Add(name, v)
						}
					case "button", "reset", "image", "file":
					default:
						if name != "" {
							v := n.Get("value")
							vals.Add(name, v)
						}
					}
				case "textarea":
					if name != "" {
						v := nodeValue(n)
						vals.Add(name, v)
					}
				case "button":
					if name != "" && n == submitter {
						vals.Add(name, n.Get("value"))
					}
				case "select":
					if name != "" {
						if v := selectValue(n); v != "" {
							vals.Add(name, v)
						}
					}
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return vals
}

func selectValue(sel *dom.Node) string {
	var first, chosen string
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement && n.Tag == "option" {
			v := n.Get("value")
			if v == "" {
				v = strings.TrimSpace(n.TextContent())
			}
			if first == "" {
				first = v
			}
			if n.HasAttr("selected") {
				chosen = v
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(sel)
	if chosen != "" {
		return chosen
	}
	return first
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
	top.Walk(func(n *dom.Node) {
		switch {
		case n.Type != dom.TypeElement || forms.Form(n) != form:
		case n.Tag == "select":
			for _, o := range layout.Options(n) {
				o.ResetLive()
			}
		case n.Tag == "input" || n.Tag == "textarea":
			n.ResetLive()
		}
	})
	p.closeBubble()
	p.Changed()
}

func (p *Page) selectRadio(radio *dom.Node) {
	name := radio.Get("name")
	form := associatedForm(p.Doc, radio)
	root := p.Doc
	if root == nil {
		root = form
	}
	if name != "" && root != nil {
		var walk func(*dom.Node)
		walk = func(n *dom.Node) {
			if n == nil {
				return
			}
			if n.Type == dom.TypeElement && n.Tag == "input" && inputType(n) == "radio" && n.Get("name") == name && associatedForm(p.Doc, n) == form {
				n.SetLive("checked", "", false)
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(root)
	}
	radio.SetLive("checked", "", true)
}

func (p *Page) labelTarget(label *dom.Node) *dom.Node {
	if forID := strings.TrimSpace(label.Get("for")); forID != "" && p.Doc != nil {
		return p.Doc.ByID(forID)
	}
	var found *dom.Node
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil || found != nil {
			return
		}
		if n.Type == dom.TypeElement && (n.Tag == "input" || n.Tag == "textarea" || n.Tag == "select" || n.Tag == "button") {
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
	var list []*dom.Node
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement {
			if n.HasAttr("hidden") || n.Tag == "template" || n.Tag == "script" || n.Tag == "style" {
				return
			}
			if p.Styles != nil {
				if st := p.Styles[n]; st != nil && strings.EqualFold(st.Display, "none") {
					return
				}
			}
			if takesFocus(n) && (n == cur || !strings.HasPrefix(strings.TrimSpace(n.Get("tabindex")), "-")) {
				list = append(list, n)
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	if d := p.modal(); d != nil {
		walk(d)
	} else {
		walk(p.Doc)
	}
	if len(list) == 0 {
		return nil
	}
	idx := -1
	for i, n := range list {
		if n == cur {
			idx = i
			break
		}
	}
	if reverse {
		if idx <= 0 {
			return list[len(list)-1]
		}
		return list[idx-1]
	}
	return list[(idx+1)%len(list)]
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
	if fid := strings.TrimSpace(n.Get("form")); fid != "" {
		if doc != nil {
			if f := doc.ByID(fid); f != nil && f.Type == dom.TypeElement && f.Tag == "form" {
				return f
			}
		}
		return nil
	}
	return enclosingForm(n)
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
	t := strings.ToLower(strings.TrimSpace(n.Get("type")))
	if t == "" {
		return "text"
	}
	return t
}

func isEditableNode(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement || n.HasAttr("disabled") {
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

func isClickableControl(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	switch n.Tag {
	case "button", "label", "select":
		return true
	case "input":
		t := inputType(n)
		return t == "checkbox" || t == "radio" || t == "submit" || t == "button" || t == "reset"
	}
	return false
}

func nodeValue(n *dom.Node) string {
	if n == nil {
		return ""
	}
	if v := n.Get("value"); v != "" || n.HasAttr("value") {
		return v
	}
	if n.Tag == "textarea" {
		return n.TextContent()
	}
	return ""
}

func setNodeValue(n *dom.Node, v string) {
	if n == nil {
		return
	}
	n.SetLive("value", v, true)
	if n.Tag == "textarea" {
		n.ReplaceChildren(nil)
		if v != "" {
			_ = n.InsertBefore(&dom.Node{Type: dom.TypeText, Text: v, Owner: n.Document()}, nil)
		}
	}
}
