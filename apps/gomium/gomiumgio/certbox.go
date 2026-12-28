package gomiumgio

import (
	"context"
	_ "embed"
	"encoding/json"
	"html"
	"image"
	"log"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"github.com/darianmavgo/gomium/web/certview"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
)

// The certificate viewer is Chromium's own page (chrome://view-cert) in a box over the page
// whose certificates it shows, or over the developer tools if they have a window of their own.
const (
	certURL = "chrome://view-cert"
	certDo  = certURL + "/do" // what: close, or export with the certificate's index
)

// Copied from Chromium (BSD-style license, The Chromium Authors); certificate.js is its script
// with the elements that it uses, put together by esbuild.
var (
	//go:embed ntp/certificate.html
	certHTML string
	//go:embed ntp/certificate.css
	certCSS string
	//go:embed ntp/certificate.js
	certJS string
)

// certPageHTML is the page for chain in one piece, with all that it asks the browser for.
func certPageHTML(chain [][]byte, in *time.Location) string {
	fields := [][]certview.Node{}
	for _, c := range chain {
		fields = append(fields, certview.Fields(c, in))
	}
	about, _ := json.Marshal(certview.About(chain, in))
	all, _ := json.Marshal(fields)
	args, _ := json.Marshal(string(about))
	bridge := `window.chrome = window.chrome || {};
chrome.getVariableValue = () => ` + string(args) + `;
chrome.send = (command, args) => {
	if (command === "requestCertificateFields") Promise.resolve().then(() => cr.webUIResponse(args[0], true, certFields[args[1]]));
	else if (command === "exportCertificate") location.href = "` + certDo + `?what=export&index=" + args[0];
};
const certFields = ` + string(all) + `;
addEventListener("keydown", (e) => { if (e.key === "Escape" && !e.defaultPrevented) location.href = "` + certDo + `?what=close"; });
`
	pairs := []string{
		`<link rel="stylesheet" href="chrome://resources/css/chrome_shared.css">`, "<style>body{font-family:'Segoe UI', Tahoma, sans-serif;font-size:75%}button{font-family:'Segoe UI', Tahoma, sans-serif}</style>",
		`<link rel="stylesheet" href="certificate_viewer.css">`, "<style>" + certCSS + "</style>",
		`<script type="module" src="certificate_viewer.js"></script>`, "",
		`</body>`, "<script>(() => {" + bridge + "})();" + certJS + "</script></body>",
		`<title id="title"></title>`, `<title id="title">` + html.EscapeString(certview.Title(chain[0])) + `</title>`,
		"$i18n{textdirection}", "ltr", "$i18n{language}", "en", " $i18n{webuiRoundedIconsAttribute}", "",
	}
	for name, text := range certview.Texts() {
		pairs = append(pairs, "$i18n{"+name+"}", html.EscapeString(text))
	}
	return strings.NewReplacer(pairs...).Replace(certHTML)
}

// certBox is the viewer over a tab.
type certBox struct {
	over   *Tab
	tab    *Tab // has the page, and isn't in the strip
	chain  [][]byte
	name   string
	at     string // where the tab was
	opened chan openedCert
	shut   widget.Clickable
	scrim  int // a tag: what is around the page
	shown  bool
	loaded bool
	saves  bool
}

type openedCert struct {
	page *content.Page
	err  error
}

// showCerts opens the viewer over the tab for chain. If one is open, this waits for its end.
func (w *Tab) showCerts(chain [][]byte) {
	b := &certBox{over: w, tab: newTab(w.win, w.win.windows.NewAside()), chain: chain, name: certview.Title(chain[0]), at: w.web.url(), opened: make(chan openedCert, 1)}
	b.tab.boxed = b
	w.certs = append(w.certs, b)
	ctx := b.tab.pageContext()
	view := viewSize{w: certWide, h: certHigh, scale: 1}
	if v := w.win.view.Load(); v != nil {
		view.scale = v.dp
	}
	opt := b.tab.pageOptions(ctx, ctx, view, w.win.ensureFetcher(), nil)
	opt.Icons, opt.Passwords, opt.Permissions, opt.DarkMode = nil, nil, content.Permissions{}, false
	b.tab.opt.Go("gomium-certificate", func() {
		p, err := content.LoadHTMLWithOptions(ctx, certURL, certPageHTML(chain, time.Local), opt)
		b.opened <- openedCert{p, err}
		w.poke()
	})
	w.poke()
}

// close takes the viewer away.
func (b *certBox) close() {
	b.over.certs = slices.DeleteFunc(b.over.certs, func(o *certBox) bool { return o == b })
	b.tab.close()
	if !b.loaded {
		b.tab.win.opt.Go("gomium-certificate", func() {
			if o := <-b.opened; o.page != nil {
				_ = o.page.Close()
			}
		})
	}
	b.over.poke()
}

// asks does what the page wants of the browser. It can't go anywhere.
func (b *certBox) asks(target string) {
	u, err := url.Parse(target)
	if err != nil || "chrome://"+u.Host+u.Path != certDo {
		return
	}
	switch q := u.Query(); q.Get("what") {
	case "close":
		b.over.win.later(b.close)
	case "export":
		if i, err := strconv.Atoi(q.Get("index")); err == nil && i >= 0 && i < len(b.chain) {
			b.export(i)
		}
	}
}

// export has the person save the certificate i and those above it.
func (b *certBox) export(i int) {
	if b.saves {
		return
	}
	b.saves = true
	w, opt := b.over, b.over.win.opt
	name := downloadFilename("", "", "https://gomium.invalid/"+url.PathEscape(certview.Name(b.chain[i])), "") + ".crt"
	opt.Go("gomium-certificate", func() {
		defer w.win.later(func() { b.saves = false })
		if err := saveCert(w.ctx, opt, name, b.chain[i:]); err != nil {
			log.Printf("gomium: a certificate: %v", err)
		}
	})
}

func saveCert(ctx context.Context, opt Options, name string, chain [][]byte) error {
	if opt.SaveAs == nil || opt.WriteFile == nil {
		if opt.SaveDownload == nil {
			return errPlace
		}
		_, err := opt.SaveDownload(ctx, name, certview.File(chain, filepath.Ext(name)))
		return err
	}
	lastSaved.Lock()
	path := filepath.Join(lastSaved.dir, name)
	lastSaved.Unlock()
	path, err := opt.SaveAs(ctx, path)
	if path == "" || err != nil {
		return err
	}
	lastSaved.Lock()
	lastSaved.dir = filepath.Dir(path)
	lastSaved.Unlock()
	return opt.WriteFile(ctx, path, certview.File(chain, filepath.Ext(path)), false)
}

// The page's size, and what is above it with the title, in dp.
const (
	certWide, certHigh = 544, 628
	certTitle          = 48
)

// certOverlay draws the viewer over the tab, if one is open.
func (w *Tab) certOverlay(gtx layout.Context) {
	if len(w.certs) == 0 {
		return
	}
	b := w.certs[0]
	in := b.tab
	select {
	case o := <-b.opened:
		b.loaded = true
		if o.err != nil {
			w.showActionToast("Couldn't show the certificate: "+o.err.Error(), toolsError)
			b.close()
			return
		}
		in.web.page = o.page
		in.web.dirtyLayout, in.web.dirtyPaint = true, true
	default:
	}
	if err := in.renderer.Load().group.Failed(); err != nil {
		log.Printf("gomium: the certificate viewer has crashed: %v", err)
		b.close()
		return
	}
	// As in Chromium it goes with the site that it is of.
	if at := w.web.url(); w.toolsOf == nil && at != b.at && siteName(at) != siteName(b.at) || b.pressed(gtx) {
		gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		b.close()
		return
	}
	if in.web.page == nil {
		return
	}
	if !b.shown || gtx.Focused(&w.web.viewTag) { // what is below has no input
		b.shown = true
		gtx.Execute(key.FocusCmd{Tag: &in.web.viewTag})
	}

	all, top, strip := gtx.Constraints.Max, gtx.Dp(barH), 0 // this is drawn under the strip, and viewY counts from the window's top
	if w.toolsOf != nil {
		top = 0
	} else if w.win.full.told.IsZero() {
		strip = gtx.Dp(stripH)
	}
	under := image.Rectangle{Max: w.viewSize}.Add(image.Pt(w.viewX, w.viewY-strip))
	size := image.Pt(min(gtx.Dp(certWide), all.X), min(gtx.Dp(certTitle+certHigh), max(all.Y-top, 0)))
	box := image.Rectangle{Max: size}.Add(image.Pt((all.X-size.X)/2, top))
	for _, r := range []image.Rectangle{under, box} {
		area := clip.Rect(r).Push(gtx.Ops)
		event.Op(gtx.Ops, &b.scrim)
		pointer.CursorDefault.Add(gtx.Ops)
		area.Pop()
	}
	bg := w.pal.strip
	if w.pal.light {
		bg = w.pal.page
	}
	defer op.Offset(box.Min).Push(gtx.Ops).Pop()
	rrect(gtx, size, gtx.Dp(12), w.pal.ruleStrong)
	inner := image.Rectangle{Max: size}.Inset(1)
	defer clip.UniformRRect(inner, gtx.Dp(11)).Push(gtx.Ops).Pop()
	fill(gtx, bg, size)
	title, pad, cross := gtx.Dp(certTitle), gtx.Dp(16), gtx.Dp(28)
	room := size.X - 3*pad - cross
	w.win.labelMidIn(gtx, medium, w.win.elided(gtx, b.name, room*3/4), 15, w.pal.ink, image.Rect(pad, 0, pad+room, title))
	w.win.iconButton(gtx, &b.shut, image.Rect(size.X-pad-cross, (title-cross)/2, size.X-pad, (title+cross)/2), "close", 16, cross/2, bg, w.pal.icon, true)
	page := image.Rect(inner.Min.X, title, inner.Max.X, inner.Max.Y)
	if page.Empty() {
		return
	}
	defer op.Offset(page.Min).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: page.Size()}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(page.Size())
	in.viewX, in.viewY, in.viewSize, in.shownAt = box.Min.X+page.Min.X, strip+box.Min.Y+page.Min.Y, page.Size(), gtx.Now
	in.drawn(gtx, func(gtx layout.Context) {
		in.serveClipboard(gtx)
		in.webView(gtx)
	})
}

// pressed reports whether the person closes the box: with its button, or Escape beside its page.
func (b *certBox) pressed(gtx layout.Context) (shut bool) {
	shut = b.shut.Clicked(gtx)
	far := pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}
	for {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &b.scrim, Kinds: pointer.Press | pointer.Scroll, ScrollX: far, ScrollY: far},
			key.FocusFilter{Target: &b.scrim}, key.Filter{Focus: &b.scrim, Name: key.NameEscape}, key.Filter{Focus: &b.shut, Name: key.NameEscape})
		if !ok {
			return shut
		}
		switch e := ev.(type) {
		case pointer.Event:
			if e.Kind == pointer.Press {
				gtx.Execute(key.FocusCmd{Tag: &b.tab.web.viewTag})
			}
		case key.Event:
			shut = shut || e.State == key.Press
		}
	}
}

// siteName is the domain that at is under, for which its owner has registered.
func siteName(at string) string {
	u, err := url.Parse(at)
	if err != nil {
		return ""
	}
	return cookies.RegistrableDomain(u.Hostname())
}

// toolsHere is the developer tools that the tab's page is of, or over.
func (w *Tab) toolsHere() *toolsView {
	if w.boxed != nil {
		return w.boxed.over.toolsIn
	}
	return w.toolsIn
}
