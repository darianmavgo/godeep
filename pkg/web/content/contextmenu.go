package content

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"weak"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
	skia "github.com/darianmavgo/gomium/web/raster"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// ContextMenu is what the browser's menu for a right click has to know, as in
// Chromium's ContextMenuData.
type ContextMenu struct {
	Link string // where the link under the mouse leads
	Name string // what its attribute download calls the file

	Media string // "image", "canvas", "video", "audio" or ""
	Src   string // of the picture, video or sound
	Shown bool   // there is a picture that can be saved

	Loops, CanLoop       bool
	Controls, CanControl bool
	CanSave              bool // it is a file, not a stream

	Selected string // the text under the mouse, if it is selected
	Editable bool

	CanUndo, CanRedo, CanCopy, CanSelectAll bool

	Frame string   // the address of the innermost iframe it is in
	From  Referral // of what the menu leads to

	page   *Page
	node   *dom.Node
	in     *dom.Node // that iframe
	around *Page     // the page that has it
}

// contextMenu is the menu for a right click on target.
func (p *Page) contextMenu(target *dom.Node, docX, docY float64) *ContextMenu {
	m := &ContextMenu{page: p, node: target}
	var link *dom.Node
	for cur := target; cur != nil; cur = cur.Above() {
		if cur.Type == dom.TypeElement && (cur.Tag == "a" || cur.Tag == "area") && strings.TrimSpace(cur.Get("href")) != "" {
			if to, err := p.Resolve(cur.Get("href")); err == nil {
				link, m.Link, m.Name = cur, to, cur.Get("download")
			}
			break
		}
	}
	p.mediaMenu(m)
	m.From = p.Referral(m.Link, link)
	if m.Link == "" {
		m.From = p.Referral(m.Src, nil)
	}
	m.From.Alone = false

	m.Editable = isEditableNode(target) && !target.HasAttr("readonly") && !css.Disabled(target) || EditHost(target) != nil
	if p.selectedAt(target, docX, docY) {
		m.Selected = p.SelectedText()
	}
	m.CanCopy, m.CanSelectAll = p.SelectedText() != "", true
	switch {
	case !m.Editable:
	case EditHost(target) != nil:
		if p.Runtime != nil {
			v, _ := p.Runtime.Call("__editPast")
			m.CanUndo, m.CanRedo = toIntAny(v)&1 != 0, toIntAny(v)&2 != 0
		}
	case hasCaret(target):
		e := p.editing(target)
		m.CanUndo, m.CanRedo, m.CanSelectAll = len(e.past) > 0, len(e.future) > 0, e.text != ""
	}
	return m
}

// mediaMenu finds out what picture, video or sound m is for.
func (p *Page) mediaMenu(m *ContextMenu) {
	n := m.node
	switch n.Tag {
	case "canvas":
		m.Media = "canvas"
		m.Shown = !p.Runtime.CanvasTainted(p.canvasIDs[weak.Make(n)])
	case "img", "input", "image":
		src := p.imageSrc(n)
		if n.Tag == "input" && inputType(n) != "image" {
			return
		}
		if n.Tag == "image" {
			if src = n.Get("href"); src == "" {
				src = n.Get("xlink:href")
			}
		}
		if at, err := p.Resolve(src); err == nil && src != "" {
			m.Media, m.Src = "image", at
			m.Shown = p.picture(n) != nil && n.State&dom.Broken == 0
		}
	case "video", "audio":
		var facts struct {
			Src                     string
			Loop, Error, Live, Pipe bool
			Net                     int
			Pictures                bool
		}
		if said := p.askMedia(n, "facts"); said != "" {
			_ = json.Unmarshal([]byte(said), &facts)
		} else if src := strings.TrimSpace(n.Get("src")); src != "" { // no script has met it yet
			facts.Src, _ = p.Resolve(src)
			facts.Net, facts.Loop = 1, n.HasAttr("loop")
		}
		if facts.Src == "" && !facts.Live {
			return
		}
		m.Media, m.Src = n.Tag, facts.Src
		sound := n.Media != nil && n.Media.Sound
		if n.Tag == "video" && sound && !facts.Pictures {
			m.Media = "audio"
		}
		m.Loops, m.CanLoop = facts.Loop, !facts.Live && !facts.Error
		m.CanSave = m.Src != "" && !facts.Live && !facts.Pipe && facts.Net != 0 && facts.Net != 3 && fetch.SchemeOf(m.Src) != "file"
		m.CanControl = n.Tag == "video" && facts.Pictures && n.State&dom.Full == 0
		m.Controls = layout.HasControls(n)
		m.Shown = n.Tag == "video" && facts.Pictures && p.picture(n) != nil
	}
}

// askMedia has media.js do something with the media element n, or tell of it. It
// returns "" if media.js doesn't know n.
func (p *Page) askMedia(n *dom.Node, what string) string {
	h := p.mediaEls
	if h == nil || p.JSDOM == nil || p.Runtime == nil {
		return ""
	}
	el, ok := h.els[p.JSDOM.ID(n)]
	if !ok {
		return ""
	}
	said := ""
	p.Runtime.RunPosted(func() {
		v, err := p.Runtime.V8().Call(p.ctxOrBG(), h.handler, value.Undefined(), []value.Value{el, value.FromString(what), value.FromString("")})
		if err != nil {
			p.AddConsole("error", err.Error())
		} else if v.Kind() == value.KindString {
			said = v.Str()
		}
	})
	return said
}

// selectedAt reports whether what is at a point of target is selected.
func (p *Page) selectedAt(target *dom.Node, docX, docY float64) bool {
	if hasCaret(target) {
		if target != p.lastFocused {
			return false
		}
		e, t := p.editing(target), p.linesOf(target)
		if t == nil || e.from == e.to {
			return false
		}
		_, char := t.At(docX, docY-p.boxIndex().ShownAt(target, p.view()))
		return char >= e.from && char < e.to
	}
	from, to, ok := p.selected()
	if !ok {
		return false
	}
	_, char, on, ok := p.textUnder(docX, docY)
	return ok && on && !p.comesBefore(char, from) && p.comesBefore(char, to)
}

// pressSelected does with the selection what the right button does when it goes
// down on target: nothing on what is selected, else the caret goes there.
func (p *Page) pressSelected(target *dom.Node, docX, docY float64) (changed bool) {
	if p.selectedAt(target, docX, docY) {
		return false
	}
	p.sel.clicks = 1
	if hasCaret(target) {
		p.pressField(target, docX, docY, false)
		changed = true
	} else {
		changed = p.startSelect(target, docX, docY, false)
		if host := EditHost(target); host != nil {
			p.pressArea(host, docX, docY)
			changed = true
		}
	}
	p.sel.by, p.sel.put, p.sel.clicks, p.press.field = 0, false, 0, nil // no drag follows
	return changed
}

// Loop has the video or sound play again and again, or no more.
func (m *ContextMenu) Loop() (res ClickResult) {
	if m.page.askMedia(m.node, "loop") == "" {
		if m.node.HasAttr("loop") {
			m.node.RemoveAttr("loop")
		} else {
			m.node.SetAttr("loop", "")
		}
	}
	return m.changed()
}

// ShowControls shows the controls of the video, or hides them, whatever its
// page says about them.
func (m *ContextMenu) ShowControls() ClickResult {
	on := !layout.HasControls(m.node)
	m.node.State &^= dom.WithControls | dom.NoControls
	if on {
		_ = m.page.EnsureJS() // which works them
		m.node.State |= dom.WithControls
	} else {
		m.node.State |= dom.NoControls
	}
	m.page.boxDirty, m.page.frameDirty = true, true
	return m.changed()
}

func (m *ContextMenu) changed() ClickResult {
	m.page.ConsumeDOMChanged()
	if m.around != nil {
		m.around.frameDirty = true
	}
	return ClickResult{Changed: true}
}

// Node is what was clicked.
func (m *ContextMenu) Node() *dom.Node { return m.node }

// ReloadFrame loads the iframe again.
func (m *ContextMenu) ReloadFrame() ClickResult {
	if m.around == nil || !m.around.inDocument(m.in) {
		return ClickResult{}
	}
	m.around.goFrameFrom(m.in, m.Frame, m.page.Referral(m.Frame, nil))
	return ClickResult{Changed: true}
}

// Picture is what the canvas or the video shows now, and a name for a file of
// it.
func (m *ContextMenu) Picture() (img image.Image, name string) {
	name = "download.png"
	switch at := m.page.picture(m.node).(type) {
	case nil:
		if m.Media != "canvas" {
			return nil, ""
		}
		size := func(name string, or int) int { // nothing is drawn on it yet
			if n, err := strconv.Atoi(m.node.Get(name)); err == nil && n > 0 && n <= 1<<14 {
				return n
			}
			return or
		}
		img = image.NewNRGBA(image.Rect(0, 0, size("width", 300), size("height", 150)))
	case *mediaPicture:
		img = at.frame
	case *movingPicture:
		img = at.of.Image
	default:
		img = skia.Raw(at)
	}
	if m.Media != "canvas" {
		at, _ := strconv.ParseFloat(m.page.askMedia(m.node, "at"), 64)
		name = fmt.Sprintf("videoframe_%d.png", int64(math.Round(at*1000)))
	}
	return img, name
}

// Take is what to save of the address to, which is the link's or the picture's.
func (m *ContextMenu) Take(to string) WindowAsk {
	ask := WindowAsk{Do: WindowDownload, URL: to, From: m.From}
	if to == m.Link {
		ask.Name = m.Name
	}
	if u, err := url.Parse(to); err == nil && u.Scheme == "blob" && m.page.fetcher != nil {
		ask.Blob, _ = m.page.fetcher.Do(m.page.ctxOrBG(), fetch.Request{Method: http.MethodGet, URL: to, InitiatorOrigin: m.page.initiator()})
	}
	return ask
}
