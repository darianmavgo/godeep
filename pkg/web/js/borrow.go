package js

import (
	"slices"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// A page may use the functions of a frame for itself, as in
// frame.contentWindow.addEventListener.call(window, …): to have those that no
// script has replaced. The functions of the prelude only know the objects of
// their own page, so the page's own ones, as they were at first, stand in.

// borrowed are the interfaces whose methods are lent that way.
var borrowed = [...]string{"EventTarget", "Node", "Element", "HTMLElement", "Document", "DocumentFragment", "ShadowRoot", "CharacterData", "Window", "History", "Storage", "XMLHttpRequest",
	"HTMLInputElement", "HTMLTextAreaElement", "HTMLSelectElement", "HTMLIFrameElement", "HTMLImageElement", "HTMLScriptElement", "HTMLAnchorElement", "HTMLFormElement", "HTMLCanvasElement", "HTMLMediaElement",
	"Event", "NodeList", "CSSStyleDeclaration", "DOMTokenList", "MessagePort", "Response", "Request", "Headers", "Date", "Map", "Set", "WeakMap", "RegExp",
	"Performance", "Navigator", "Screen", "HTMLLinkElement", "HTMLTemplateElement", "HTMLSlotElement", "URL", "URLSearchParams", "FormData", "Blob", "DOMParser", "MutationObserver",
	"Function", "Object", "Array", "String", "Promise"}

// forAll is the first of borrowed whose functions work on the objects of any
// page: only a frame's are changed for the page's own.
var forAll = slices.Index(borrowed[:], "Function")

type firstFunctions struct {
	global value.Snapshot
	protos [len(borrowed)]value.Snapshot
}

type functionName struct {
	of   int // in borrowed, or -1 for the window
	key  string
	kind byte
}

func (r *Runtime) noteFunctions() {
	g := r.v8iso.Global()
	r.first.global = g.Snapshot()
	for i, name := range borrowed {
		c, _ := g.Get(name)
		if !c.IsCallable() {
			continue
		}
		if p, ok := c.Object(r.v8iso.Shapes()).Get("prototype"); ok && p.IsObject() {
			r.first.protos[i] = p.Object(r.v8iso.Shapes()).Snapshot()
		}
	}
}

func (f *firstFunctions) each(do func(functionName, value.Value)) {
	f.global.Functions(func(key string, kind byte, fn value.Value) { do(functionName{-1, key, kind}, fn) })
	for i := range f.protos {
		f.protos[i].Functions(func(key string, kind byte, fn value.Value) { do(functionName{i, key, kind}, fn) })
	}
}

// lend finds the function of the outer page or the frame that does for this,
// an object of its own, what f of the other one does for theirs.
func (b *Bridge) lend(home int, f, this value.Value) (value.Value, bool) {
	if !this.IsObject() {
		return f, false
	}
	far := v8.IsFar(this)
	if far && !this.IsCallable() {
		return f, false
	}
	b.compare(home)
	if far && !slices.Contains(b.passes[home], f) {
		return f, false
	}
	own, ok := b.lent[home][f]
	return own, ok
}

// same finds the function of the other one that does there what f does at home.
func (b *Bridge) same(home int, f value.Value) (value.Value, bool) {
	b.compare(home)
	own, ok := b.lent[home][f]
	return own, ok && !b.general[home][f]
}

// compare fills in lent[home].
func (b *Bridge) compare(home int) {
	if b.lent[home] == nil {
		theirs, ours := b.inner.r, b.outer.r
		if home == 0 {
			theirs, ours = ours, theirs
		}
		names := map[functionName]value.Value{}
		ours.first.each(func(n functionName, fn value.Value) { names[n] = fn })
		b.lent[home], b.general[home] = map[value.Value]value.Value{}, map[value.Value]bool{}
		theirs.first.each(func(n functionName, fn value.Value) {
			if own, ok := names[n]; ok {
				b.lent[home][fn] = own
				if n.of >= forAll {
					b.general[home][fn] = true
				}
				if n.of >= 0 && borrowed[n.of] == "Function" && (n.key == "call" || n.key == "apply" || n.key == "bind") {
					b.passes[home] = append(b.passes[home], fn)
				}
			}
		})
	}
}
