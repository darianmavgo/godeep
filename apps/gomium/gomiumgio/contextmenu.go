package gomiumgio

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/search"
)

// The menu of a right click on a page, as Chromium 162 builds it in
// RenderViewContextMenu::InitMenu: the same entries in the same order. What
// Gomium has no use for is missing; docs/gomium/SettingsMap.md lists it.

// openContextMenu opens the menu for m at a place in the page's view.
func (w *Tab) openContextMenu(m *content.ContextMenu, at image.Point) {
	page := w.web.page
	still := func() bool { return (w.win.tab() == w || w.win.tab() == w.toolsOf) && w.web.page == page }
	items := w.contextItems(m)
	for i := range items {
		act := items[i].act
		items[i].act = func(gtx layout.Context) {
			if still() {
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
				act(gtx)
			}
		}
	}
	w.win.menu.show(at.Add(image.Pt(w.viewX, w.viewY)), 0, items)
	w.win.menu.still = still
	w.poke()
}

// contextItems is what is in the menu for m.
func (w *Tab) contextItems(m *content.ContextMenu) (items []menuItem) {
	line := false
	sep := func() { line = len(items) > 0 }
	add := func(it menuItem, enabled bool) {
		it.line, it.off, line = line, !enabled, false
		it.label = menuCase(it.label)
		items = append(items, it)
	}
	do := func(run func() content.ClickResult) func(layout.Context) {
		return func(layout.Context) {
			w.script(func(*content.Page, *dom.Node) content.ClickResult { return run() }, func(res content.ClickResult) { w.applyWebResult(res, 0) })
		}
	}
	copied := func(text string) func(layout.Context) {
		return func(gtx layout.Context) {
			copyText(gtx, text)
		}
	}
	open := func(to string) func(layout.Context) {
		return func(layout.Context) { w.win.openTabFrom(m.From, to, false) }
	}
	// The site isn't told more of the page than by a tab, and the window has no
	// way back to it, as with rel=noopener.
	openWindow := func(to string) func(layout.Context) {
		return func(layout.Context) { w.win.openWindowFrom(m.From, to) }
	}
	save := func(to string) func(layout.Context) {
		return func(layout.Context) {
			var ask content.WindowAsk
			w.script(func(*content.Page, *dom.Node) content.ClickResult {
				ask = m.Take(to)
				return content.ClickResult{}
			}, func(content.ClickResult) { w.saveOwn(ask, m.Media == "image" && to == m.Src) })
		}
	}
	copyPicture := func(layout.Context) {
		var img image.Image
		w.script(func(*content.Page, *dom.Node) content.ClickResult {
			img, _ = m.Picture()
			return content.ClickResult{}
		}, func(content.ClickResult) { w.copyPicture(img) })
	}
	savePicture := func(layout.Context) {
		var img image.Image
		var name string
		w.script(func(*content.Page, *dom.Node) content.ClickResult {
			img, name = m.Picture()
			return content.ClickResult{}
		}, func(content.ClickResult) { w.savePicture(img, name) })
	}

	selected := strings.TrimSpace(m.Selected)
	page := m.Link == "" && m.Media == "" && m.Selected == "" && !m.Editable
	builtIn := isBuiltInURL(w.web.url())
	if w.web.full {
		add(menuItem{label: "Exit full screen", keys: "Esc", act: func(layout.Context) { w.leaveFull() }}, true)
		sep()
	}
	if page {
		add(menuItem{label: "&Back", keys: keysFor(cmdBack), act: func(layout.Context) { w.goBack(-1) }}, w.can(-1))
		add(menuItem{label: "&Forward", keys: keysFor(cmdForward), act: func(layout.Context) { w.goBack(1) }}, w.can(1))
		add(menuItem{label: "&Reload", keys: keysFor(cmdReload), act: func(layout.Context) { w.reload() }}, true)
		sep()
		add(menuItem{label: "Save &as...", keys: keysFor(cmdSave), act: func(layout.Context) { w.savePage() }}, !builtIn)
	}
	if m.Link != "" {
		add(menuItem{label: "Open link in new &tab", act: open(m.Link)}, true)
		if w.opt.NewWindow != nil {
			add(menuItem{label: "Open link in new &window", icon: "openinnew", act: openWindow(m.Link)}, true)
			add(menuItem{label: "Open link in inco&gnito window", icon: "incognito", act: func(layout.Context) { w.win.openIncognito(m.Link) }}, !w.win.incognito())
		}
		sep()
		add(menuItem{label: "Save lin&k as...", act: save(m.Link)}, savable(m.Link))
		if strings.HasPrefix(m.Link, "mailto:") {
			add(menuItem{label: "Copy &email address", act: copied(mailOf(m.Link))}, true)
		} else {
			add(menuItem{label: "Copy link addr&ess", act: copied(m.Link)}, true)
		}
		if m.Media != "" {
			sep()
		}
	}
	loops := func() {
		add(menuItem{label: "&Loop", check: true, on: m.Loops, act: do(m.Loop)}, m.CanLoop)
		add(menuItem{label: "Show all &controls", check: true, on: m.Controls, act: do(m.ShowControls)}, m.CanControl)
		sep()
	}
	switch m.Media {
	case "image":
		add(menuItem{label: "Open &image in new tab", icon: "image", act: open(m.Src)}, !isBuiltInURL(m.Src))
		add(menuItem{label: "Sa&ve image as...", act: save(m.Src)}, m.Shown)
		if w.opt.CopiesPictures {
			add(menuItem{label: "Cop&y image", act: copyPicture}, m.Shown)
		}
		add(menuItem{label: "C&opy image address", act: copied(m.Src)}, true)
	case "canvas":
		add(menuItem{label: "Sa&ve image as...", act: savePicture}, m.Shown)
		if w.opt.CopiesPictures {
			add(menuItem{label: "Cop&y image", act: copyPicture}, m.Shown)
		}
	case "video":
		loops()
		add(menuItem{label: "&Open video in new tab", act: open(m.Src)}, m.CanSave)
		add(menuItem{label: "Save video &frame as...", act: savePicture}, m.Shown)
		add(menuItem{label: "Sa&ve video as...", act: save(m.Src)}, m.CanSave)
		if w.opt.CopiesPictures {
			add(menuItem{label: "Cop&y video frame", act: copyPicture}, m.Shown)
		}
		add(menuItem{label: "C&opy video address", act: copied(m.Src)}, m.Src != "" && fetch.SchemeOf(m.Src) != "blob")
	case "audio":
		loops()
		add(menuItem{label: "&Open audio in new tab", act: open(m.Src)}, m.CanSave)
		add(menuItem{label: "Sa&ve audio as...", act: save(m.Src)}, m.CanSave)
		add(menuItem{label: "C&opy audio address", act: copied(m.Src)}, m.Src != "" && fetch.SchemeOf(m.Src) != "blob")
	}
	command := func(k string) func(layout.Context) {
		return func(layout.Context) { w.webKeyInput(content.KeyInputEvent{Key: k, Told: true}) }
	}
	copyOut := menuItem{label: "&Copy", keys: "Ctrl+C", act: func(gtx layout.Context) { w.copyOut(gtx, "copy") }}
	if m.Editable {
		paste := func(gtx layout.Context) { gtx.Execute(clipboard.ReadCmd{Tag: &w.web.viewTag}) } // which is text only
		if m.Selected == "" && len(items) == 0 {
			add(menuItem{label: "&Undo", keys: "Ctrl+Z", act: command("Undo")}, m.CanUndo)
			add(menuItem{label: "&Redo", keys: "Ctrl+Shift+Z", act: command("Redo")}, m.CanRedo)
			sep()
		}
		add(menuItem{label: "Cu&t", keys: "Ctrl+X", act: func(gtx layout.Context) { w.copyOut(gtx, "cut") }}, m.CanCopy)
		add(copyOut, m.CanCopy)
		add(menuItem{label: "&Paste", keys: "Ctrl+V", act: paste}, true)
		add(menuItem{label: "Paste as plain text", keys: "Ctrl+Shift+V", act: paste}, true)
		add(menuItem{label: "Select &all", keys: "Ctrl+A", act: command("SelectAll")}, m.CanSelectAll)
		sep()
	} else if m.Selected != "" {
		sep()
		add(copyOut, m.CanCopy)
	}
	if selected != "" {
		words, engine, isSearch := oneLine(selected), w.win.engine(), false
		to := normalizeAddressBarTarget(words, nil, func(words string) string {
			isSearch = true
			return engine.URL(words, search.By{Page: search.OnOther, Took: -1})
		})
		show := func(layout.Context) { w.win.openTab(to, true) }
		shown := strings.ReplaceAll(shortened(words, maxSelectionText), "&", "&&")
		if isSearch {
			add(menuItem{icon: "search", label: "&Search " + strings.ReplaceAll(engine.Name, "&", "&&") + " for “" + shown + "”", own: true, act: show}, true)
		} else if s := fetch.SchemeOf(to); to != m.Link && (s == "http" || s == "https") {
			add(menuItem{label: "&Go to " + shown, own: true, act: show}, true)
		}
	}
	sep()
	source := func(at string) (func(layout.Context), bool) {
		return func(layout.Context) { w.win.openTab("view-source:"+at, true) }, at != "" && !isBuiltInURL(at) && fetch.SchemeOf(at) != "view-source"
	}
	if page {
		act, can := source(w.web.url())
		add(menuItem{label: "&View page source", keys: keysFor(cmdSource), act: act}, can)
	}
	if m.Frame != "" && page {
		act, can := source(m.Frame)
		add(menuItem{label: "&View frame source", act: act}, can && savable(m.Frame))
		add(menuItem{label: "Reload &frame", act: do(m.ReloadFrame)}, true)
	}
	add(menuItem{label: "I&nspect", act: func(gtx layout.Context) {
		w.openTools("elements", func(f *devtools.Frontend) {
			f.Show("elements")
			w.tools.Do(func(p *content.Page) {
				if p != nil {
					f.Session.Overlay().Inspect(m.Node())
				}
			})
		})
	}}, true)
	return items
}

// savable reports whether the browser itself gets what is at an address.
func savable(at string) bool {
	return slices.Contains([]string{"http", "https", "blob", "data"}, fetch.SchemeOf(at))
}

// mailOf is whom a mailto: address is for.
func mailOf(at string) string {
	to, _, _ := strings.Cut(strings.TrimPrefix(at, "mailto:"), "?")
	if plain, err := url.PathUnescape(to); err == nil {
		return plain
	}
	return to
}

// maxSelectionText is how much of the selected text an entry shows.
const maxSelectionText = 50

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

// shortened is s with at most n characters, cut after a word (Chromium's
// gfx::TruncateString).
func shortened(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := n - 1
	for i := cut; i > 0; i-- {
		if unicode.IsSpace(r[i]) {
			cut = i
			break
		}
	}
	return strings.TrimRightFunc(string(r[:cut]), unicode.IsSpace) + "…"
}

// savePage saves the file of the page shown.
func (w *Tab) savePage() {
	at := w.web.url()
	if at == "" || isBuiltInURL(at) {
		return
	}
	w.saveOwn(content.WindowAsk{Do: content.WindowDownload, URL: strings.TrimPrefix(at, "view-source:"), Name: w.web.title()}, false)
}

// saveOwn saves what the person wants from the menu. No site is asked about,
// and what is there already is not loaded again.
func (w *Tab) saveOwn(a content.WindowAsk, picture bool) {
	var header http.Header
	if picture {
		header = http.Header{"Accept": {w.win.ensureFetcher().Mode().Get("request.accept.image")}}
	}
	w.getFile(a, fetch.Request{Cache: "force-cache", Header: header}, false)
}

// savePicture saves img as a PNG file.
func (w *Tab) savePicture(img image.Image, name string) {
	if img == nil {
		return
	}
	w.opt.Go("gomium-download", func() {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			w.tell(&downloadResult{filename: name, err: err})
			return
		}
		w.tell(w.store(w.ctx, name, "", &fetch.Response{Header: http.Header{"Content-Type": {"image/png"}}, Body: b.Bytes()}))
	})
}

// copyPicture puts img in the clipboard, at one of the next frames.
func (w *Tab) copyPicture(img image.Image) {
	if img == nil {
		return
	}
	w.opt.Go("gomium-copy", func() {
		var b bytes.Buffer
		if png.Encode(&b, img) == nil {
			w.copiedPicture.Store(&b)
			w.poke()
		}
	})
}

// repost gives the page a right click that has closed a menu.
func (w *Tab) repost(gtx layout.Context, at image.Point, mods key.Modifiers) {
	x, y := at.X-w.viewX, at.Y-w.viewY
	if t := w.tools; t != nil && t.front != nil && t.out.Load() == nil && y >= 0 && !image.Pt(x, y).In(image.Rectangle{Max: w.viewSize}) {
		t.tab.repost(gtx, at, mods)
		return
	}
	if w.web.page == nil || w.web.viewW <= 0 || x < 0 || y < 0 || x >= w.viewSize.X || y >= w.viewSize.Y {
		return
	}
	k := float64(w.viewSize.X) / w.web.viewW
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		e := pointer.Event{Kind: kind, Source: pointer.Mouse, Modifiers: mods}
		if kind == pointer.Press {
			e.Buttons = pointer.ButtonSecondary
		}
		e.Position.X, e.Position.Y = float32(x), float32(y)
		if w.web.away != nil {
			w.holdEvent(gtx, e)
		} else {
			w.otherButton(e, float64(x)/k+w.web.scrollX, float64(y)/k+w.web.scrollY)
		}
	}
}

func copyText(gtx layout.Context, s string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
}

// mnemonic is the letter after the & in a menu's label, and the label without
// it; && is one &.
func mnemonic(label string) (text string, letter rune) {
	var b strings.Builder
	for i := 0; i < len(label); i++ {
		if label[i] == '&' && i+1 < len(label) {
			i++
			if label[i] != '&' && letter == 0 {
				r, _ := utf8.DecodeRuneInString(label[i:])
				letter = unicode.ToLower(r)
			}
		}
		b.WriteByte(label[i])
	}
	return b.String(), letter
}
