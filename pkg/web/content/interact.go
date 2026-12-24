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
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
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
	VideoURL string
	ScrollTo *float64
	Post     *FormSubmission
}

// KeyInputEvent describes a keyboard action routed to a focused DOM element.
type KeyInputEvent struct {
	Text  string
	Key   string // "Backspace", "Delete", "Enter", "Tab", "Escape", ...
	Shift bool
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
	res, err := f.Do(ctx, fetch.Request{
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
	if opt.ReferrerPolicy == "" && res.Header != nil {
		opt.ReferrerPolicy = res.Header.Get("Referrer-Policy")
	}
	page, loadErr := LoadHTMLWithOptions(ctx, finalURL, string(res.Body), opt)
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
// since.
func (p *Page) ScrollViewport(dst *image.NRGBA, scale float64, focused *dom.Node, from int) (extentW, extentH float64) {
	was := p.lastBox
	vw := float64(dst.Bounds().Dx()) / scale
	p.SetViewport(vw, float64(dst.Bounds().Dy())/scale)
	box := p.LayoutBox(vw, focused)
	if box == nil || box != was {
		return p.RenderViewport(dst, scale, focused)
	}
	paint.Scroll(dst, box, scale, from)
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
		if cur.Tag == "video" && !p.playsMedia(cur) {
			if src := p.videoSourceURL(cur); src != "" {
				return src, "pointer"
			}
		}
		if cur.Tag == "a" && strings.TrimSpace(cur.Get("href")) != "" {
			if abs, err := p.Resolve(cur.Get("href")); err == nil {
				href = abs
			} else {
				href = cur.Get("href")
			}
			return href, "pointer"
		}
		if isEditableNode(cur) {
			return "", "text"
		}
		if isClickableControl(cur) {
			cursor = "pointer"
		}
	}
	return href, cursor
}

// Click handles a primary mouse click at CSS document coordinates (docX, docY).
func (p *Page) Click(docX, docY float64, currentFocus *dom.Node) ClickResult {
	var res ClickResult
	if p == nil || p.Doc == nil {
		return res
	}
	box := p.LayoutBox(p.viewportW, currentFocus)
	if box == nil {
		return res
	}
	if p.MenuOpen() {
		return p.clickMenu(docX, docY)
	}
	if res, took := p.clickFrame(docX, docY, currentFocus); took {
		return res
	}
	target := box.HitTest(docX, docY, p.view())
	if target == nil {
		if currentFocus != nil {
			p.dispatchFocus(currentFocus, nil)
			res.Blur = true
			res.Changed = true
		}
		return res
	}
	if target.Type == dom.TypeText && target.Parent != nil {
		target = target.Parent
	}
	res.Handled = true

	if layout.HasControls(target) {
		_ = p.EnsureJS() // which works them, on a page without scripts too
	}
	// Dispatch real DOM mouse events when a JS runtime is active.
	p.keyFocus = false
	prevented, downPrevented := p.dispatchMouseClick(target, docX, docY)
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	if p.consumePending(&res) {
		return res
	}
	if prevented {
		return res
	}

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
		if sel := cur; cur.Tag == "select" || cur.Tag == "option" {
			for sel != nil && sel.Tag != "select" {
				sel = sel.Parent
			}
			if sel == nil || sel.HasAttr("disabled") || downPrevented {
				return res
			}
			if sel != currentFocus {
				p.dispatchFocus(currentFocus, sel)
			}
			res.Focus = sel
			res.Changed = true
			if layout.IsMenu(sel) {
				p.openMenu(sel)
			} else if cur.Tag == "option" && !layout.Disabled(cur) {
				p.choose(sel, cur, &res)
			}
			return res
		}
		if cur.Tag == "input" {
			t := inputType(cur)
			if t == "checkbox" || t == "radio" {
				if cur.HasAttr("disabled") {
					return res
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
					cur.RemoveAttr("checked")
				} else {
					cur.SetAttr("checked", "")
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
					resetForm(p.Doc, form)
					p.Changed()
					res.Changed = true
				}
				return res
			case "button":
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
					resetForm(p.Doc, form)
					p.Changed()
					res.Changed = true
				}
			}
			return res
		}
		if cur.Tag == "video" {
			if src := p.videoSourceURL(cur); src != "" && !p.onVideoControl(cur, docX, docY) {
				res.VideoURL = src
				return res
			}
		}
		if cur.Tag == "a" {
			rawHref := strings.TrimSpace(cur.Get("href"))
			if rawHref == "" {
				continue
			}
			if strings.HasPrefix(rawHref, "#") {
				if y, ok := p.scrollForFragment(rawHref[1:]); ok {
					res.ScrollTo = &y
				}
				return res
			}
			if strings.HasPrefix(strings.ToLower(rawHref), "javascript:") {
				code := strings.TrimSpace(rawHref[len("javascript:"):])
				if code != "" && p.EnsureJS() == nil {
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
					if y, ok := p.scrollForFragment(frag); ok {
						res.ScrollTo = &y
						return res
					}
				}
				res.Navigate = abs
				return res
			}
		}
	}

	if currentFocus != nil {
		p.dispatchFocus(currentFocus, nil)
		res.Blur = true
		res.Changed = true
	}
	return res
}

// KeyInput routes keyboard text or control keys to the focused DOM element.
func (p *Page) KeyInput(focused *dom.Node, ev KeyInputEvent) ClickResult {
	var res ClickResult
	if p == nil || p.Doc == nil {
		return res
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
		next := p.nextFocusable(focused, ev.Shift)
		if next != focused {
			p.keyFocus = true
			p.dispatchFocus(focused, next)
			res.Focus = next
			if next == nil {
				res.Blur = true
			}
			res.Handled = true
			res.Changed = true
		}
		return res
	}
	if focused == nil {
		return res
	}
	if ev.Key == "Escape" {
		p.dispatchFocus(focused, nil)
		res.Blur = true
		res.Handled = true
		res.Changed = true
		return res
	}

	res.Handled = true
	res.Focus = focused
	prevented := p.dispatchKeyEvent(focused, "keydown", ev.Key, ev.Text)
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

	if focused.Tag == "select" {
		p.keySelect(focused, ev, &res)
	}
	if isEditableNode(focused) {
		val := nodeValue(focused)
		inputType, data := "", (*string)(nil)
		newVal := val
		switch ev.Key {
		case "Backspace", "Delete":
			if len(val) > 0 {
				_, size := utf8.DecodeLastRuneInString(val)
				newVal = val[:len(val)-size]
				inputType = "deleteContentBackward"
				if ev.Key == "Delete" {
					inputType = "deleteContentForward"
				}
			}
		case "Enter":
			if focused.Tag == "textarea" {
				newVal = val + "\n"
				inputType = "insertLineBreak"
			} else if form := associatedForm(p.Doc, focused); form != nil {
				p.activateFormSubmit(form, focused, &res)
				p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
				return res
			}
		default:
			if ev.Text != "" {
				t := ev.Text
				newVal = val + t
				inputType, data = "insertText", &t
			}
		}
		// beforeinput can cancel the edit; input reports it.
		if inputType != "" && !p.dispatchInputEvent(focused, "beforeinput", inputType, data) {
			setNodeValue(focused, newVal)
			p.Changed()
			p.dispatchInputEvent(focused, "input", inputType, data)
			res.Changed = true
		}
	}
	p.dispatchKeyEvent(focused, "keyup", ev.Key, ev.Text)
	if p.ConsumeDOMChanged() {
		res.Changed = true
	}
	p.consumePending(&res)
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
	if p.Runtime == nil {
		return imgs, 0, false
	}
	if p.scrollY != p.tickScrollY {
		p.tickScrollY = p.scrollY
		_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(p.Doc), "scroll", true)
		_, _ = p.Runtime.Call("__scheduleObserverCheck")
	}
	p.tellScrolled()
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
	wf := p.Runtime.WantsFrame()
	p.Runtime.Tick(wf)
	if title, _ := p.Doc.Title(); title != "" {
		p.Title = title
	}
	p.stepMotions()
	framesDirty, framesWait, framesWant := p.tickFrames()
	playing := p.tickMedia()
	dirty = p.ConsumeDOMChanged() || imgs || framesDirty
	if d, ok := p.Runtime.NextTimer(); ok {
		nextWait = d
		more = more || d == 0 // due already: the timers ran out of budget
	}
	if framesWait > 0 && !more {
		nextWait = minWait(nextWait, framesWait)
	}
	if _, d := p.inMotion(); d > 0 && !more {
		nextWait = minWait(nextWait, d)
	}
	return dirty, nextWait, more || playing || framesWant || p.Runtime.WantsFrame()
}

// HasMedia reports whether the page has video or audio to look after, whose
// decoders tell nobody when they have something.
func (p *Page) HasMedia() bool { return p != nil && p.mediaEls != nil && len(p.mediaEls.players) > 0 }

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

func (p *Page) scrollForFragment(frag string) (float64, bool) {
	if frag == "" || p.Doc == nil {
		return 0, false
	}
	if target := p.Doc.ByID(frag); target != nil {
		return p.ScrollYForNode(target)
	}
	var found *dom.Node
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil || found != nil {
			return
		}
		if n.Type == dom.TypeElement && n.Tag == "a" && n.Get("name") == frag {
			found = n
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
	return p.ScrollYForNode(found)
}

func sameDocFragment(cur, next string) (string, bool) {
	u1, err1 := url.Parse(cur)
	u2, err2 := url.Parse(next)
	if err1 != nil || err2 != nil || u2.Fragment == "" {
		return "", false
	}
	u1.Fragment, u2.Fragment = "", ""
	if u1.String() == u2.String() {
		return u2.Fragment, true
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
		mx, my = docX-p.pointer.x, docY-p.pointer.y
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
	if p == nil || p.Doc == nil {
		return false
	}
	if changed, in := p.hoverMenu(docX, docY); in {
		return changed
	}
	if p.pointer.known && p.pointer.x == docX && p.pointer.y == docY {
		return false
	}
	target := p.HitTest(docX, docY)
	if target != nil && target.Type == dom.TypeText {
		target = target.Parent
	}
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
	init := p.mouseInitJSON(target, docX, docY, 0, 0, 0)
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

// dispatchMouseClick dispatches the trusted event sequence of a primary
// click at (x, y) on target, as Chrome does: the pointer moves there first
// (MouseMove), then pointerdown, mousedown, pointerup, mouseup and click
// (a PointerEvent). downPrevented reports a canceled mousedown (which keeps
// focus where it is), prevented a canceled click.
func (p *Page) dispatchMouseClick(target *dom.Node, x, y float64) (prevented, downPrevented bool) {
	if p.Runtime == nil || p.JSDOM == nil || target == nil {
		return false, false
	}
	p.MouseMove(x, y)
	down := p.mouseInitJSON(target, x, y, 1, 0, 0.5)
	downM := p.mouseInitJSON(target, x, y, 1, 1, 0.5)
	up := p.mouseInitJSON(target, x, y, 0, 0, 0)
	upM := p.mouseInitJSON(target, x, y, 0, 1, 0)
	v, err := p.Runtime.Call("__interactClick", p.JSDOM.ID(target), down, downM, up, upM)
	if err != nil {
		return false, false
	}
	n := toIntAny(v)
	return n&1 != 0, n&2 != 0
}

func (p *Page) dispatchFocus(old, next *dom.Node) {
	if p.Runtime == nil || p.JSDOM == nil {
		p.setFocusState(next)
		return
	}
	if old != nil && old != next {
		_, _ = p.Runtime.Call("__blurByID", p.JSDOM.ID(old))
	}
	if next != nil {
		_, _ = p.Runtime.Call("__focusByID", p.JSDOM.ID(next))
	}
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
	// keyCode, which and code come from the key name (KeyboardEvent in the
	// events prelude).
	v, err := p.Runtime.Call("__interactKey", p.JSDOM.ID(target), typ, k)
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
func keyMakesPress(ev KeyInputEvent) bool {
	if ev.Key == "Enter" {
		return true
	}
	return ev.Key == "" && ev.Text != ""
}

func (p *Page) activateFormSubmit(form, submitter *dom.Node, res *ClickResult) {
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
		return
	}
	u, err := url.Parse(abs)
	if err != nil {
		return
	}
	u.RawQuery = vals.Encode()
	p.PendingNav = u.String()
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

func resetForm(doc, form *dom.Node) {
	root := form
	if doc != nil {
		root = doc
	}
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement && (n.Tag == "input" || n.Tag == "textarea") && associatedForm(doc, n) == form {
			switch n.Tag {
			case "input":
				t := inputType(n)
				if t == "checkbox" || t == "radio" {
					n.RemoveAttr("checked")
				} else if t != "submit" && t != "button" && t != "reset" && t != "hidden" {
					n.SetAttr("value", "")
				}
			case "textarea":
				setNodeValue(n, "")
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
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
				n.RemoveAttr("checked")
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(root)
	}
	radio.SetAttr("checked", "")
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
			if !n.HasAttr("disabled") && (n == cur || strings.TrimSpace(n.Get("tabindex")) != "-1") {
				if isEditableNode(n) || (n.Tag == "input" && inputType(n) != "hidden") || n.Tag == "button" || n.Tag == "select" || (n.Tag == "a" && n.Get("href") != "") {
					list = append(list, n)
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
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
	n.SetAttr("value", v)
	if n.Tag == "textarea" {
		n.ReplaceChildren(nil)
		if v != "" {
			_ = n.InsertBefore(&dom.Node{Type: dom.TypeText, Text: v, Owner: n.Document()}, nil)
		}
	}
}

// onVideoControl reports whether what is at a point of the video n works on
// its own, and doesn't play it.
func (p *Page) onVideoControl(n *dom.Node, x, y float64) bool {
	b := layout.FindBox(p.lastBox, n)
	if b == nil || b.MediaFace == nil {
		return false
	}
	kind, _ := b.MediaPartAt(x-b.X, y-b.Y)
	return kind == "mute" || kind == "timeline" || kind == "menu"
}

// videoSourceURL extracts and resolves the media URL from a <video src="...">
// element or its first child <source src="..."> element.
func (p *Page) videoSourceURL(n *dom.Node) string {
	if n == nil || n.Type != dom.TypeElement || n.Tag != "video" {
		return ""
	}
	raw := strings.TrimSpace(n.Get("src"))
	if raw == "" {
		for _, c := range n.Children {
			if c != nil && c.Type == dom.TypeElement && c.Tag == "source" {
				if s := strings.TrimSpace(c.Get("src")); s != "" {
					raw = s
					break
				}
			}
		}
	}
	if raw == "" {
		return ""
	}
	if abs, err := p.Resolve(raw); err == nil && abs != "" {
		return abs
	}
	return raw
}
