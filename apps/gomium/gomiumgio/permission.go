package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// Chromium's question whether a site may have something, under the address
// (chrome/browser/ui/views/permissions/permission_prompt_bubble_base_view.cc).
// Answers count for the site and are kept in godeep.db (web_site_settings).

const (
	// Closed that often without an answer, a site can't ask for a week
	// (components/permissions/permission_decision_auto_blocker.cc).
	closedMost = 3
	closedFor  = 7 * 24 * time.Hour
	// A button does nothing until the question has been there for this long: it
	// may come up where somebody is about to click.
	questionReady = 500 * time.Millisecond
)

// permissionKinds are what can be asked for: the line and the icon that say so.
var permissionKinds = map[string]struct {
	line, icon string
	name       string // in the list of what a site may use
	setting    string // the row of browser_settings with what counts before anybody answers
	once       bool   // can be allowed for this time only
}{
	content.LocalNetwork:         {"Access other devices on your local network", "router", "Local network", "site_permission.local-network", false},
	content.LoopbackNetwork:      {"Access other apps and services on this device", "desktop", "Apps on device", "site_permission.loopback-network", false},
	content.Microphone:           {"Use your microphones", "mic", "Microphone", "site_permission.media-stream-mic", true},
	content.Camera:               {"Use your cameras", "videocam", "Camera", "site_permission.media-stream-camera", true},
	content.ClipboardRead:        {"See text and images copied to the clipboard", "clipboard", "Clipboard", "site_permission.clipboard", false},
	content.Notifications:        {"Show notifications", "info", "Notifications", "site_permission.notifications", false},
	siteSound:                    {"Play sound", "volumeup", "Sound", "site_permission.sound", false}, // never asked, chosen in a tab's menu
	content.JavaScript:           {"Use JavaScript", "code", "JavaScript", "site_permission.javascript", false},
	content.Images:               {"Show images", "info", "Images", "site_permission.images", false},
	content.Popups:               {"Send pop-ups", "newwindow", "Pop-ups and redirects", "site_permission.popups", false},
	content.MixedScript:          {"Load insecure content", "info", "Insecure content", "site_permission.mixed-script", false},
	content.Autoplay:             {"Autoplay media", "volumeup", "Autoplay", "site_permission.autoplay", false},
	content.Cookies:              {"Use cookies", "info", "Cookies", "site_permission.cookies", false},
	content.AutomaticFullscreen:  {"Enter fullscreen automatically", "desktop", "Automatic fullscreen", "site_permission.automatic-fullscreen", false},
	content.AutoPictureInPicture: {"Automatically enter picture-in-picture", "newwindow", "Automatic picture-in-picture", "site_permission.auto-picture-in-picture", false},
	content.DurableStorage:       {"Keep data stored persistently", "info", "Persistent storage", "site_permission.durable-storage", false},
	content.StorageAccess:        {"Use embedded content storage", "info", "Embedded content", "site_permission.storage-access", false},
	content.WindowPlacement:      {"Manage windows on your displays", "desktop", "Window management", "site_permission.window-placement", false},
	content.SpeakerSelection:     {"Select audio output devices", "volumeup", "Speaker selection", "site_permission.speaker-selection", false},
	content.LocalFonts:           {"Use fonts installed on your device", "info", "Fonts", "site_permission.local-fonts", false},
	content.IdleDetection:        {"Know when you're actively using your device", "info", "Your device use", "site_permission.idle-detection", false},
	content.KeyboardLock:         {"Lock your keyboard", "info", "Keyboard lock", "site_permission.keyboard-lock", false},
	content.PointerLock:          {"Lock your mouse pointer", "info", "Pointer lock", "site_permission.pointer-lock", false},
	automaticDownloads:           {"Download multiple files", "download", "Automatic downloads", "site_permission.automatic-downloads", false},
}

type siteKind struct{ site, kind string }

// question is one that is shown or waits to be. Guarded by siteAnswers.mu.
type question struct {
	site    string
	kinds   []string
	folder  string        // for the developer tools, and no site
	waiting int           // who asked; the question goes with the last
	done    chan struct{} // closed with the answer
	allowed bool
}

// toldSites is what sites were told since the first window of a profile opened,
// before what godeep.db has.
type toldSites struct {
	mu      sync.Mutex
	own     map[siteKind]settings.WebSiteSetting
	changes atomic.Int64
}

// siteAnswers are the window's.
type siteAnswers struct {
	mu sync.Mutex

	once  map[siteKind]*onceGrant // allowed for this time
	front string                  // the site of the tab in front, while there is one of those
	uses  []*deviceUse
}

// questions are a tab's. Only the first is shown.
type questions struct {
	list []*question // guarded by siteAnswers.mu

	// Of the window's goroutine:
	shown                   *question
	since                   time.Time
	yes, once, no, closeBtn widget.Clickable
	at                      map[string]image.Rectangle // the buttons, by name, in the tab
}

// told is what a site was told, or an empty answer.
func (p *Profile) told(ctx context.Context, site, kind string) settings.WebSiteSetting {
	k := siteKind{site, kind}
	p.sites.mu.Lock()
	s, ok := p.sites.own[k]
	p.sites.mu.Unlock()
	if ok {
		return s
	}
	if s, ok := storedAnswer(ctx, p.store, k); ok {
		return s
	}
	if s, _ := storedAnswer(ctx, p.below, k); s.Answer == "block" || slices.Contains(inherited, kind) {
		return s
	}
	return settings.WebSiteSetting{}
}

func storedAnswer(ctx context.Context, st *settings.Store, k siteKind) (settings.WebSiteSetting, bool) {
	if st == nil {
		return settings.WebSiteSetting{}, false
	}
	all, err := st.WebSiteSettings(ctx)
	i := slices.IndexFunc(all, func(s settings.WebSiteSetting) bool { return s.Site == k.site && s.Kind == k.kind })
	if err != nil || i < 0 {
		return settings.WebSiteSetting{}, false
	}
	return all[i], true
}

// state is what a site may, as navigator.permissions says it, but for what a
// window allows for this time.
func (p *Profile) state(ctx context.Context, site, kind string) string {
	s := stateOf(p.told(ctx, site, kind), time.Now())
	if s != "prompt" {
		return s
	}
	switch p.fetcher.Mode().Get(permissionKinds[kind].setting) {
	case "allow":
		return "granted"
	case "block":
		return "denied"
	}
	return s
}

// stateOf is what an answer means now, as navigator.permissions says it.
func stateOf(s settings.WebSiteSetting, now time.Time) string {
	switch {
	case s.Answer == "allow":
		return "granted"
	case s.Answer == "block", s.Closed >= closedMost && now.Sub(s.Changed) < closedFor:
		return "denied"
	}
	return "prompt"
}

// tell keeps an answer: allow, block, once, which is only for this window and
// time, reset, or "" for a question that was closed.
func (w *Window) tell(site string, kinds []string, answer string) {
	for _, kind := range kinds {
		k, now := siteKind{site, kind}, time.Now()
		w.answers.mu.Lock()
		delete(w.answers.once, k)
		if answer == "once" {
			if w.answers.once == nil {
				w.answers.once = map[siteKind]*onceGrant{}
			}
			w.answers.once[k] = &onceGrant{at: now, seen: now}
		} else if answer != "allow" {
			w.answers.stop(k)
		}
		w.answers.mu.Unlock()
		if answer == "once" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		s := w.profile.told(ctx, site, kind)
		cancel()
		closed := 0
		if answer == "" {
			closed = s.Closed + 1
		}
		s = settings.WebSiteSetting{Site: site, Kind: kind, Answer: answer, Closed: closed, Changed: now}
		if answer == "reset" {
			s = noAnswer(site, kind)
		}
		told := &w.profile.sites
		told.mu.Lock()
		if told.own == nil {
			told.own = map[siteKind]settings.WebSiteSetting{}
		}
		told.own[k] = s
		told.mu.Unlock()
		told.changes.Add(1)
		if st := w.opt.Store; st != nil {
			w.keep("gomium-permission", func(ctx context.Context) { _ = st.WebSiteSettingPut(ctx, s) })
		}
	}
}

// permissions is how the pages of the tab ask.
func (w *Tab) permissions() content.Permissions {
	return content.Permissions{
		Ask: w.ask,
		Answer: func(site, kind string) string {
			if _, ok := permissionKinds[kind]; !ok {
				return "denied"
			}
			ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
			defer cancel()
			return w.win.state(ctx, site, kind)
		},
		Using:     w.using,
		Clipboard: w.readClipboard,
		PickColor: w.pickColor,
		Notify:    w.win.opt.Notify,
	}
}

// ask asks the person, unless they have answered, and waits for the answer or
// the end of ctx. It is called by loads and pages, not by the window.
func (w *Tab) ask(ctx context.Context, site string, kinds ...string) bool {
	left := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		if _, ok := permissionKinds[kind]; !ok {
			return false
		}
		switch w.win.state(ctx, site, kind) {
		case "denied":
			return false
		case "prompt":
			left = append(left, kind)
		}
	}
	if len(left) == 0 {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	mu := &w.win.answers.mu
	mu.Lock()
	var q *question
	if i := slices.IndexFunc(w.asked.list, func(q *question) bool { return q.site == site && slices.Equal(q.kinds, left) }); i >= 0 {
		q = w.asked.list[i]
	} else {
		q = &question{site: site, kinds: left, done: make(chan struct{})}
		w.asked.list = append(w.asked.list, q)
	}
	q.waiting++
	mu.Unlock()
	w.poke()
	select {
	case <-q.done:
		return q.allowed
	case <-ctx.Done():
	case <-w.ctx.Done():
	}
	w.unask(q)
	return false
}

// unask is for one who no longer waits for the answer.
func (w *Tab) unask(q *question) {
	mu := &w.win.answers.mu
	mu.Lock()
	if q.waiting--; q.waiting == 0 {
		w.asked.list = slices.DeleteFunc(w.asked.list, func(o *question) bool { return o == q })
	}
	mu.Unlock()
	w.poke()
}

// answer ends the question that is shown.
func (w *Tab) answer(answer string) {
	q := w.asked.shown
	if q == nil {
		return
	}
	w.win.tell(q.site, q.kinds, answer)
	mu := &w.win.answers.mu
	mu.Lock()
	defer mu.Unlock()
	w.asked.shown = nil
	at := slices.Index(w.asked.list, q)
	if at < 0 {
		return // everybody who asked is gone
	}
	w.asked.list = slices.Delete(w.asked.list, at, at+1)
	q.allowed = answer == "allow" || answer == "once"
	close(q.done)
}

// questionShown brings up the next question, or takes away one that nobody
// waits for any more, and handles its buttons.
func (w *Tab) questionShown(gtx layout.Context) bool {
	a := &w.asked
	mu := &w.win.answers.mu
	mu.Lock()
	var first *question
	if len(a.list) > 0 {
		first = a.list[0]
	}
	mu.Unlock()
	if first != a.shown {
		a.shown, a.since = first, gtx.Now
		if first != nil && w.web.full {
			w.leaveFull() // whose question it is has to be seen
		}
		a.yes, a.once, a.no, a.closeBtn = widget.Clickable{}, widget.Clickable{}, widget.Clickable{}, widget.Clickable{}
	}
	if first == nil {
		return false
	}
	early := gtx.Now.Sub(a.since) < questionReady
	for _, b := range []struct {
		c      *widget.Clickable
		answer string
	}{{&a.yes, "allow"}, {&a.once, "once"}, {&a.no, "block"}, {&a.closeBtn, ""}} {
		if b.c.Clicked(gtx) && !early && !w.win.driven() {
			w.answer(b.answer)
			return false
		}
	}
	return true
}

// driven reports whether a program gave the desktop input in the last minute, as
// navigator.webdriver has it. It can't answer in the person's place: the question
// stays until they do.
func (w *Window) driven() bool {
	f := w.ensureFetcher()
	return f.Automated != nil && f.Automated(time.Now())
}

// siteShown is a site as Chromium names it there: without https, which goes
// without saying, and its end, which says whose it is, if it's too long.
func siteShown(site string) string {
	s := strings.TrimPrefix(site, "https://")
	if r := []rune(s); len(r) > 60 {
		s = "…" + string(r[len(r)-59:])
	}
	return s
}

// questionOverlay draws the question under the address.
func (w *Tab) questionOverlay(gtx layout.Context) {
	if !w.questionShown(gtx) {
		return
	}
	q, a := w.asked.shown, &w.asked
	if q.folder != "" {
		w.folderQuestion(gtx, q.folder)
		return
	}
	w.bubble(gtx, &a.at, 320, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		// From the top: the title beside the X, a line for each thing asked for,
		// and the buttons.
		pad, x0, btn := gtx.Dp(16), gtx.Dp(28), gtx.Dp(36)
		bg, ink := w.tonal()
		y := pad + w.wrapped(gtx, siteShown(q.site)+" wants to", 16, image.Pt(pad, pad), width-2*pad-x0) + gtx.Dp(12)
		w.win.iconButton(gtx, &a.closeBtn, image.Rect(width-gtx.Dp(12)-x0, gtx.Dp(12), width-gtx.Dp(12), gtx.Dp(12)+x0), "close", 16, x0/2, color.NRGBA{}, w.pal.icon, true)
		once := false
		for _, kind := range q.kinds {
			k := permissionKinds[kind]
			once = once || k.once
			h := w.wrapped(gtx, k.line, 13, image.Pt(pad+gtx.Dp(28), y), width-2*pad-gtx.Dp(28))
			drawIcon(gtx, k.icon, image.Pt(pad+gtx.Dp(10), y+h/2), gtx.Dp(20), w.pal.icon)
			y += h + gtx.Dp(8)
		}
		y += gtx.Dp(8)
		if once { // three, one above the other
			for i, c := range []*widget.Clickable{&a.yes, &a.once, &a.no} {
				name := [...]string{"Allow while visiting the site", "Allow this time", "Never allow"}[i]
				at[name] = image.Rect(pad, y, width-pad, y+btn)
				w.textButton(gtx, c, at[name], name, bg, ink)
				y += btn + gtx.Dp(8)
			}
			return y - gtx.Dp(8) + pad
		}
		w.answerButtons(gtx, at, [2]string{"Block", "Allow"}, width-pad, y, btn, bg, ink)
		return y + btn + pad
	})
}

// answerButtons are no and yes, named so, side by side with their right end at bx.
func (w *Tab) answerButtons(gtx layout.Context, at map[string]image.Rectangle, names [2]string, bx, y, high int, bg, ink color.NRGBA) {
	left, right := &w.asked.no, &w.asked.yes // yes is where the system has its OK
	if runtime.GOOS == "windows" {
		left, right, names = right, left, [2]string{names[1], names[0]}
	}
	for i, c := range []*widget.Clickable{right, left} {
		name := names[1-i]
		bw := w.win.labelWidth(gtx, name, 13) + 2*gtx.Dp(16)
		at[name] = image.Rect(bx-bw, y, bx, y+high)
		w.textButton(gtx, c, at[name], name, bg, ink)
		bx -= bw + gtx.Dp(8)
	}
}

// tonal are the colors of a button there: its own and its text's.
func (w *Tab) tonal() (bg, ink color.NRGBA) {
	if w.pal.light {
		return rgb(0xd3e3fd), rgb(0x041e49)
	}
	return rgb(0x004a77), rgb(0xc2e7ff)
}

// bubble draws a box under the address with what draw puts in it, which returns
// its height and notes its buttons in at. Clicks in it aren't the page's.
func (w *Tab) bubble(gtx layout.Context, at *map[string]image.Rectangle, wide unit.Dp, draw func(gtx layout.Context, width int, at map[string]image.Rectangle) int) image.Rectangle {
	return w.bubbleAt(gtx, w.ac.anchorX, at, wide, draw)
}

// bubbleAt is bubble with its left side at x, if there is room.
func (w *Tab) bubbleAt(gtx layout.Context, x int, at *map[string]image.Rectangle, wide unit.Dp, draw func(gtx layout.Context, width int, at map[string]image.Rectangle) int) image.Rectangle {
	return w.bubbleFrom(gtx, image.Pt(x, gtx.Dp(barH)+gtx.Dp(2)), at, wide, draw)
}

// bubbleFrom is bubble with its corner at from, if there is room.
func (w *Tab) bubbleFrom(gtx layout.Context, from image.Point, at *map[string]image.Rectangle, wide unit.Dp, draw func(gtx layout.Context, width int, at map[string]image.Rectangle) int) image.Rectangle {
	width := min(gtx.Dp(wide), gtx.Constraints.Max.X-gtx.Dp(8))
	x, top := min(max(gtx.Dp(4), from.X), gtx.Constraints.Max.X-width-gtx.Dp(4)), from.Y
	bg, line := w.bubbleColors()
	*at = map[string]image.Rectangle{}
	inside := op.Record(gtx.Ops)
	size := image.Pt(width, draw(gtx, width, *at))
	drawn := inside.Stop()
	for name, r := range *at {
		(*at)[name] = r.Add(image.Pt(x, top))
	}

	defer op.Offset(image.Pt(x, top)).Push(gtx.Ops).Pop()
	rrect(gtx, size, gtx.Dp(12), line)
	in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	rrect(gtx, size.Sub(image.Pt(2, 2)), gtx.Dp(11), bg)
	in.Pop()
	defer clip.UniformRRect(image.Rectangle{Max: size}.Inset(1), gtx.Dp(11)).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, at)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: at, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
	pointer.CursorDefault.Add(gtx.Ops)
	drawn.Add(gtx.Ops)
	return image.Rectangle{Max: size}.Add(image.Pt(x, top))
}

// bubbleColors are the colors of a bubble and of the line around it.
func (w *Tab) bubbleColors() (bg, line color.NRGBA) {
	if w.pal.light {
		return w.pal.page, w.pal.rule
	}
	return rgb(0x191b1f), rgb(0x33353a)
}

// wrapped draws s at at in lines as wide as room, and returns their height.
func (w *Tab) wrapped(gtx layout.Context, s string, size unit.Sp, at image.Point, room int) int {
	l := material.Label(w.th, size, s)
	l.Font, l.Color = prose, w.pal.ink
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(room, 1), 1<<16)}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	return l.Layout(gtx).Size.Y
}

// textButton is a filled button with round ends.
func (w *Tab) textButton(gtx layout.Context, c *widget.Clickable, r image.Rectangle, name string, bg, ink color.NRGBA) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		rrect(gtx, r.Size(), r.Dy()/2, bg)
		if c.Hovered() || gtx.Focused(c) {
			rrect(gtx, r.Size(), r.Dy()/2, over(bg, ink, 0x18))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		gw := w.win.weighedWidth(gtx, name, 13, font.Medium)
		w.win.labelMidIn(gtx, medium, name, 13, ink, image.Rect((r.Dx()-gw)/2, 0, r.Dx(), r.Dy()))
		return layout.Dimensions{Size: r.Size()}
	})
}
