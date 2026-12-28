package content

import (
	"cmp"
	"context"
	"encoding/json"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/layout"
)

// Emulation is another device that a tab is to be, for the developer tools. It isn't
// changed once a page has it: another device is another Emulation. Zero values are
// what the tab has itself.
type Emulation struct {
	Metrics       bool    // Width to Overlay count
	Width, Height float64 // of the view, in CSS pixels
	Ratio         float64 // pixels of the screen for a CSS pixel
	Scale         float64 // at which the view is shown
	Mobile        bool    // it is a telephone or a tablet
	Meta          bool    // <meta name="viewport"> counts, as on one
	Overlay       bool    // scroll bars take no room
	ScreenW       float64
	ScreenH       float64
	Placed        bool // the view is at X, Y of the screen
	X, Y          float64
	Orientation   string // such as "portrait-primary"
	Angle         int

	Touch int               // how many fingers the screen knows; 0: it is none to touch
	Mouse bool              // what the mouse does is what a finger does
	Media string            // the media type
	Is    map[string]string // media features

	Identity *fetch.Identity // for requests and scripts
	Platform string          // navigator.platform
	CPUs     int             // navigator.hardwareConcurrency
	NoJS     bool            // for the next pages
	Zone     string          // the time zone, such as "Asia/Tokyo"
	Locale   string          // the language of Intl
	Slow     float64         // how many times slower than this computer
	Place    *Place          // what navigator.geolocation finds

	Vision    string // the weakness of the eyes that see the page, see Vision
	Focus     bool   // the page has the focus and is in front, whatever the window says
	NoBars    bool   // there are no scroll bars, neither in the page nor of the window
	NoCookies bool   // document.cookie knows none
	Driven    bool   // navigator.webdriver tells that a program works the page

	TextSize, FixedSize int               // of text without a size, and of monospace; 0: as the person has it
	Families            map[string]string // the fonts that words such as "serif" stand for; "": that of text without any

	Insets       map[string]string // the edges that something covers, by their names for env()
	TextScale    float64           // how much larger the person has text in all programs; 0: as it is
	NoImages     []string          // types of pictures that it can't show, such as "image/avif"
	Tier         string            // how fast it is: navigator.cpuPerformance
	SaveData     bool              // navigator.connection.saveData
	Time         *js.Steering      // the clock of the pages, if the tools steer it
	Crease       *Crease           // what parts its screen in two
	Posture      string            // "folded" or "continuous"; "": as it is
	Sensors      map[string]Sensor // by their names in the Emulation domain, such as "gyroscope"
	Tilts        int               // counts how often the events for the orientation are to begin anew
	Idle         []string          // the states of the person and of the screen for IdleDetector; nil: as they are
	Backdrop     *color.NRGBA      // what is behind a page without a background; nil: as it is
	NoLocalFonts bool              // a font rule finds no installed font: for fonts asked for from now on
	Darken       bool              // automatic dark mode: pages without dark colors get some
}

// Crease is the fold or the hinge of a device, from At to End in CSS pixels of its view:
// from the left if it is Upright, else from the top.
type Crease struct {
	Upright bool `json:"upright"`
	At      int  `json:"at"`
	End     int  `json:"end"`
}

// Place is somewhere on Earth, or with Unknown nowhere. What isn't said is nil.
type Place struct {
	Unknown          bool     `json:"unknown,omitempty"`
	Latitude         float64  `json:"latitude"`
	Longitude        float64  `json:"longitude"`
	Accuracy         float64  `json:"accuracy"`
	Altitude         *float64 `json:"altitude,omitempty"`
	AltitudeAccuracy *float64 `json:"altitudeAccuracy,omitempty"`
	Heading          *float64 `json:"heading,omitempty"`
	Speed            *float64 `json:"speed,omitempty"`
}

func (e *Emulation) metrics() bool { return e != nil && e.Metrics }

// media is what e says that media queries are to hear.
func (e *Emulation) media() *css.Device {
	if e == nil || e.Touch == 0 && e.Media == "" && len(e.Is) == 0 && e.Posture == "" && e.Crease == nil && !e.NoBars && !e.NoJS && !e.metrics() {
		return nil
	}
	d := &css.Device{Type: e.Media, Is: map[string]string{}, Overlay: e.Metrics && e.Overlay || e.NoBars}
	if e.Touch > 0 {
		d.Is["hover"], d.Is["any-hover"], d.Is["pointer"], d.Is["any-pointer"] = "none", "none", "coarse", "coarse"
	}
	if e.NoJS {
		d.Is["scripting"] = "none"
	}
	if c := e.Crease; c != nil && c.Upright {
		d.Is["horizontal-viewport-segments"] = "2"
	} else if c != nil {
		d.Is["vertical-viewport-segments"] = "2"
	}
	if e.Posture != "" {
		d.Is["device-posture"] = e.Posture
	}
	for name, v := range e.Is {
		if v != "" {
			d.Is[name] = v
		}
	}
	return d
}

// Context is ctx, for the load of a page in a tab that is e, whose view has the size w
// by h without e.
func (e *Emulation) Context(ctx context.Context, s fetch.Screen) context.Context {
	if e.metrics() {
		s.Width, s.Height, s.Ratio = cmp.Or(e.Width, s.Width), cmp.Or(e.Height, s.Height), cmp.Or(e.Ratio, s.Ratio)
	}
	if e != nil {
		if v := e.Is["prefers-color-scheme"]; v != "" {
			s.Dark = v == "dark"
		}
		if v := e.Is["prefers-reduced-motion"]; v != "" {
			s.Calm = v == "reduce"
		}
	}
	ctx = fetch.WithScreen(ctx, s)
	if e != nil && e.Identity != nil {
		ctx = fetch.WithIdentity(ctx, e.Identity)
	}
	return ctx
}

// emulated is what a page has of an Emulation.
type emulated struct {
	away bool // it is that of a worker
	*Emulation
	media          *css.Device
	givenW, givenH float64 // the size and the ratio that the window gave the page
	givenRatio     float64
	fit            deviceFit
	own            float64 // the scale that the person has given the page, 0 for none
	plain          bool    // there is no device, only that scale: the window is taken for one
}

// deviceFit is how much of a page its device shows.
type deviceFit struct {
	w, h  float64 // of the view
	scale float64 // of the page in it
	least float64 // the smallest that it can have: scripts see a window as large as that shows
	most  float64
}

// ShownAs is how a window has to show a page.
type shownAs struct{ scale, w, h float64 }

// ShownScale is the scale at which a window shows the page and finds the mouse in it,
// whose own scale is scale: another one while a device is emulated. Any goroutine may ask.
func (p *Page) ShownScale(scale float64) float64 {
	if p != nil {
		if s := p.shownAs.Load(); s != nil {
			return scale * s.scale
		}
	}
	return scale
}

// DeviceScale is how large the emulated device is shown, 1 without one.
func (p *Page) DeviceScale() float64 {
	if !p.onDevice() {
		return 1
	}
	return cmp.Or(p.emu.Scale, 1)
}

// ViewSize is the size of what a window shows of the page, in CSS pixels, if an
// emulated device says it. Else ok is false, and it is the window's. Any goroutine may ask.
func (p *Page) ViewSize() (w, h float64, ok bool) {
	if p != nil {
		if s := p.shownAs.Load(); s != nil {
			return s.w, s.h, true
		}
	}
	return 0, 0, false
}

// Emulate has the page be on another device, or with nil on its own again. What a
// script has kept, such as whether there is a touch screen, is as it was until the page
// is loaded again, as in Chromium.
func (p *Page) Emulate(e *Emulation) {
	if p == nil || p.emu.Emulation == e {
		return
	}
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__emulating")
	}
	was := p.emu
	w, h, ratio := p.viewportW, p.viewportH, p.PixelRatio()
	if was.metrics() && p.iframeDepth == 0 {
		w, h, ratio = was.givenW, was.givenH, was.givenRatio
	}
	p.emulates(e)
	p.emu.givenW, p.emu.givenH, p.emu.givenRatio = w, h, ratio
	told := false // of another size, and with it that media queries may have other answers
	id := (*fetch.Identity)(nil)
	if e != nil {
		id = e.Identity
	}
	if p.iframeDepth == 0 {
		p.asker.SetIdentity(id)
		if e.metrics() {
			ratio = cmp.Or(e.Ratio, ratio)
		}
		if ratio != p.PixelRatio() {
			p.ratio, p.resized = ratio, true
			p.chooseAgain()
		}
		p.fitDevice(nil)
		if w, h = p.sizeFor(w, h); true {
			told = p.setSize(w, h)
		}
	}
	p.stylesDirty, p.boxDirty, p.frameDirty = true, true, true
	if p.styler != nil {
		p.styler.SetDarkMode(p.DarkMode())
	}
	p.tellScreen()
	if !told {
		p.mediaIsOther()
	}
	p.slowsDown()
	for _, f := range p.frames {
		if f.page != nil {
			f.page.Emulate(e)
		}
	}
	p.SetHidden(p.behind)
	p.SetFocused(!p.keysAway)
	if p.Runtime != nil {
		p.emu.puts(p.Runtime)
		_, _ = p.Runtime.Call("__emulated", p.deviceForScripts())
		if !p.resized {
			_, _ = p.Runtime.Call("__notifyMediaChange")
		}
	}
	p.tellResized()
	for _, w := range p.workers {
		w.tell(func(sub *Page) { sub.emulatesWorker(e) })
	}
	if p.update != nil {
		p.update()
	}
}

// emulatesWorker is Emulate for the page of a worker, which has nothing to show.
func (p *Page) emulatesWorker(e *Emulation) {
	p.emu = emulated{Emulation: e, media: e.media(), away: true}
	if p.Runtime != nil {
		p.emu.puts(p.Runtime)
		_, _ = p.Runtime.Call("__emulated", p.deviceForScripts())
	}
}

// puts has the scripts of r be where e is.
func (e *emulated) puts(r *js.Runtime) {
	zone, locale := "", ""
	if e.Emulation != nil {
		if e.away {
			r.SteerDate(e.Time)
		} else {
			r.Steer(e.Time)
		}
		zone, locale = e.Zone, e.Locale
	}
	r.SetPlace(zone, locale)
}

// slowly makes what the page does from now until the func is called take as much longer
// as the device is slower.
func (p *Page) slowly() func() {
	if p.Runtime == nil {
		return p.slower().Begin(nil)
	}
	return p.slower().Begin(p.Runtime.V8())
}

// slower is what does that, for the page and those in its frames, or nil. Workers have a
// thread of their own, which isn't slowed.
func (p *Page) slower() *js.Slower {
	root := p
	for root.frameOf != nil {
		root = root.frameOf
	}
	e := root.emu.Emulation
	if p.self != nil || root.slows == nil && (e == nil || e.Slow <= 1) {
		return nil
	}
	if root.slows == nil {
		root.slows = &js.Slower{}
	}
	return root.slows
}

// slowsDown is told that the emulated device may be another.
func (p *Page) slowsDown() {
	s := p.slower()
	if s != nil && p.frameOf == nil {
		rate := 1.0
		if e := p.emu.Emulation; e != nil {
			rate = e.Slow
		}
		s.SetRate(rate)
	}
	if p.Runtime != nil {
		p.Runtime.Slower = s
	}
}

// emulates makes e that of p, without telling its scripts.
func (p *Page) emulates(e *Emulation) {
	own, plain := 0.0, p.emu.plain && !e.metrics()
	if plain || p.emu.metrics() && !p.emu.plain && e.metrics() {
		own = p.emu.own // until the tools ask for the page's own (ResetScale)
	}
	if was := p.emu.Emulation; (was != nil && was.NoLocalFonts) != (e != nil && e.NoLocalFonts) {
		p.otherLocals = true
	}
	p.emu = emulated{Emulation: e, media: e.media(), own: own}
	p.genericFonts()
	if plain {
		p.emu.plainly()
	}
	p.display = Display{}
	p.noImages.Store(nil)
	if e != nil && len(e.NoImages) > 0 {
		p.noImages.Store(&e.NoImages)
	}
	p.shownAs.Store(nil)
	if p.pinch = (pinch{}); own == 0 {
		p.spot = spot{}
	}
}

// genericFonts has the page's fonts stand for the words that a client says.
func (p *Page) genericFonts() {
	var is map[string]string
	if p.emu.Emulation != nil {
		is = p.emu.Families
	}
	p.fonts.SetGeneric(is)
}

// plainly takes the window for the device that isn't there.
func (e *emulated) plainly() {
	as := Emulation{}
	if e.Emulation != nil {
		as = *e.Emulation
	}
	as.Metrics = true
	e.Emulation, e.plain = &as, true
}

// startsAs is emulates for a page that is being made: opt says what the window is like.
func (p *Page) startsAs(e *Emulation) {
	if e == nil {
		return
	}
	p.emulates(e)
	p.hidden = p.behind && !e.Focus
	p.unfocused = p.keysAway && !e.Focus
	p.emu.givenW, p.emu.givenH, p.emu.givenRatio = p.viewportW, p.viewportH, p.PixelRatio()
	if p.iframeDepth > 0 {
		if e.SaveData {
			p.tellScreen()
		}
		return
	}
	p.asker.SetIdentity(e.Identity)
	if e.metrics() {
		p.ratio = cmp.Or(e.Ratio, p.ratio)
		p.fitDevice(nil)
		p.viewportW, p.viewportH = p.sizeFor(p.viewportW, p.viewportH)
		p.findDisplay()
		p.tellResize()
	}
	p.tellScreen()
}

// onDevice reports whether the size of p is that of an emulated device.
func (p *Page) onDevice() bool { return p.emu.metrics() && p.iframeDepth == 0 }

// deviceView is the view of the device that p is on. A side that the device doesn't have is
// the window's, which shows the page at the device's scale.
func (p *Page) deviceView() (w, h float64) {
	e := &p.emu
	if e.Emulation == nil { // it has just ended, and a frame hasn't heard yet
		return e.givenW, e.givenH
	}
	if e.Scale > 0 && e.Scale != 1 {
		return cmp.Or(e.Width, math.Round(e.givenW/e.Scale)), cmp.Or(e.Height, math.Round(e.givenH/e.Scale))
	}
	return cmp.Or(e.Width, e.givenW), cmp.Or(e.Height, e.givenH)
}

// sizeFor is the size for the layout of p if the window gives it w by h.
func (p *Page) sizeFor(w, h float64) (float64, float64) {
	if !p.onDevice() {
		return w, h
	}
	vw, vh := p.deviceView()
	if !p.emu.Meta {
		return vw, vh
	}
	lw, lh, _, _, _ := p.viewportMeta().resolve(vw, vh)
	return max(1, lw), max(1, lh)
}

// sizeNow is for a script that asks for sizes: the page may have got another
// <meta name="viewport"> since it was laid out.
func (p *Page) sizeNow() {
	if !p.onDevice() || !p.emu.Meta || !p.boxDirty && !p.stylesDirty && p.lastBox != nil {
		return
	}
	if p.setSize(p.sizeFor(p.viewportW, p.viewportH)) {
		p.fitDevice(nil)
	}
}

// givenRoom is told that the window has w by h px of the page's at the scale that it is
// shown at. A device without a size of its own takes all of the room.
func (p *Page) givenRoom(w, h float64) {
	if s := p.shownAs.Load(); s != nil {
		by := cmp.Or(p.ShownBy, s.scale)
		w, h = w*by, h*by
	}
	if math.Abs(w-p.emu.givenW) < 0.01 && math.Abs(h-p.emu.givenH) < 0.01 {
		return
	}
	p.emu.givenW, p.emu.givenH = w, h
	if p.emu.Width == 0 || p.emu.Height == 0 {
		p.fitDevice(p.lastBox)
		p.boxDirty = true
	}
}

// drawnIn is SetViewport for a picture of w by h. One that is as large as what the emulated
// device shows says nothing of the window, which the page has back when the device ends.
func (p *Page) drawnIn(w, h float64) {
	if s := p.shownAs.Load(); s != nil && p.onDevice() && p.emu.givenW > 0 && p.emu.givenH > 0 &&
		math.Abs(w-s.w) <= 1 && math.Abs(h-s.h) <= 1 {
		p.setSize(p.sizeFor(p.emu.givenW, p.emu.givenH))
		p.tellResized()
		return
	}
	p.SetViewport(w, h)
}

// LayoutWindow is the window that the page is laid out in, if it is an emulated telephone's.
func (p *Page) LayoutWindow() (w, h float64, ok bool) {
	p.sizeNow()
	return p.viewportW, p.viewportH, p.onDevice() && p.emu.Meta
}

// fitDevice finds how much of the page the device shows, after its layout or, with nil, before.
func (p *Page) fitDevice(box *layout.Box) {
	if !p.onDevice() {
		return
	}
	w, h := p.deviceView()
	fit := deviceFit{w: w, h: h, scale: 1, least: 1, most: 1}
	if p.emu.Meta && w > 0 {
		wide, _, zoom, low, high := p.viewportMeta().resolve(w, h)
		if box != nil && p.emu.Mobile { // no less than all of it is shown
			if cw, _ := box.Extent(); cw > wide {
				wide = math.Round(cw)
			}
		}
		if zoom != viewAuto {
			low = min(low, zoom)
		}
		if low = max(low, w/max(1, wide)); high < low {
			high = low
		}
		if zoom == viewAuto {
			zoom = low
		}
		if p.emu.own > 0 {
			zoom = p.emu.own
		}
		fit.least, fit.most, fit.scale = low, high, max(low, min(high, zoom))
	}
	if !p.emu.Meta { // Chromium's limits for a page that has no say in it
		fit.most = 4
		fit.scale = max(1, min(fit.most, p.emu.own))
	}
	p.emu.fit = fit
	p.showsAs()
	sw, sh := p.spare()
	p.spot.x, p.spot.y = min(p.spot.x, sw), min(p.spot.y, sh)
}

// showsAs has the window show what p.emu.fit says.
func (p *Page) showsAs() {
	fit := &p.emu.fit
	w, h := fit.w, fit.h
	p.shownAs.Store(&shownAs{scale: cmp.Or(p.emu.Scale, 1) * fit.scale, w: w / fit.scale, h: h / fit.scale})
}

// device is d as the device says it is. Its view is that of the tab's page.
func (p *Page) onDeviceDisplay(d Display) Display {
	e, top := &p.emu, p
	if p.joint != nil && p.joint.page != nil {
		top = p.joint.page
	}
	w, h := top.deviceView()
	if e.Mobile {
		d.Window = Area{W: w, H: h}
		d.X, d.Y = 0, 0
		if e.Placed {
			d.Window.X, d.Window.Y = e.X, e.Y
		}
		d.Screen = Area{X: d.Window.X, Y: d.Window.Y, W: w, H: h}
	} else if e.Placed {
		d.Window.X, d.Window.Y = e.X, e.Y
	}
	if e.Placed || e.Mobile {
		d.X, d.Y = d.Window.X, d.Window.Y
	}
	if e.ScreenW > 0 && e.ScreenH > 0 {
		d.Screen = Area{W: e.ScreenW, H: e.ScreenH}
	}
	if d.Screen.W <= 0 { // no window, which would know
		d.Screen, d.Window = Area{W: w, H: h}, Area{W: w, H: h}
	}
	d.Free = d.Screen
	d.Ratio = top.PixelRatio()
	return d
}

// deviceForScripts is what scripts see of an emulated device, for the prelude, as JSON;
// "" without one.
func (p *Page) deviceForScripts() string {
	e := p.emu.Emulation
	if e == nil {
		return ""
	}
	out := map[string]any{"touch": e.Touch, "mobile": e.Metrics && e.Mobile, "cpus": e.CPUs, "platform": e.Platform, "noCookies": e.NoCookies}
	if at := slices.Index(tiers, e.Tier); at >= 0 {
		out["tier"] = at
	}
	if e.Metrics && e.Orientation != "" {
		out["orientation"], out["angle"] = e.Orientation, e.Angle
	}
	if e.Crease != nil {
		out["crease"] = e.Crease
	}
	if e.SaveData {
		out["saveData"] = true
	}
	if e.Idle != nil {
		out["idle"] = e.Idle
	}
	if e.Posture != "" {
		out["posture"] = e.Posture
	}
	if len(e.Sensors) > 0 || e.Tilts > 0 {
		out["sensors"], out["tilts"] = e.Sensors, e.Tilts
	}
	if e.Place != nil {
		out["place"] = e.Place
	}
	if id := e.Identity; id != nil {
		out["ua"] = id.UserAgent
		if id.Languages != "" {
			var l []string
			for one := range strings.SplitSeq(id.Languages, ",") {
				if one = strings.TrimSpace(one); one != "" {
					l = append(l, one)
				}
			}
			out["languages"] = l
		}
		if id.Hints != nil {
			out["hints"] = id.Hints
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// userAgent is the name that the page's scripts and its requests have.
func (p *Page) userAgent() string {
	if e := p.emu.Emulation; e != nil && e.Identity != nil && e.Identity.UserAgent != "" {
		return e.Identity.UserAgent
	}
	if p.fetcher != nil {
		if ua := p.fetcher.GetUserAgent(); ua != "" {
			return ua
		}
	}
	return fetch.ResolveUserAgent("chrome")
}

// BrowserHints are the client hints of the browser itself, whatever device the page is on.
func (p *Page) BrowserHints() (h fetch.ClientHints) {
	if p == nil || p.fetcher == nil {
		return h
	}
	if own, ok := p.fetcher.OwnHints(); ok {
		return own
	}
	h, _ = fetch.ClientHintsFor(p.fetcher.GetUserAgent())
	return h
}

// mobileOptimized is cc's IsMobileOptimized: the page asks for the width of the device
// (WebFrameWidgetImpl::UpdateViewportDescription), fits it, or can't be zoomed.
func (p *Page) mobileOptimized() bool {
	if !p.onDevice() || !p.emu.Meta {
		return true
	}
	if m := p.viewportMeta(); m.said {
		large := m.zoom >= 1 || m.least >= 1
		if m.maxW == viewWidth && (large || m.zoom == viewAuto) || m.maxW == viewAuto && large {
			return true
		}
	}
	wide := p.viewportW
	if p.lastBox != nil {
		w, _ := p.lastBox.Extent()
		wide = max(wide, w)
	}
	return p.emu.fit.least == p.emu.fit.most || wide <= p.emu.fit.w+0.15
}
