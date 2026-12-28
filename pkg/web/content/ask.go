package content

import (
	"context"
	"image/color"
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// What a page may only have if the person allows it. The names are those of
// navigator.permissions and of the allow attribute of frames.
const (
	LocalNetwork    = "local-network"    // other devices on the network
	LoopbackNetwork = "loopback-network" // programs on this machine
)

// Permissions is how a page gets at the person's answers.
type Permissions struct {
	// Ask asks for all of kinds for a site, waits, and reports whether they
	// were allowed. What was answered before isn't asked again.
	Ask func(ctx context.Context, site string, kinds ...string) bool
	// Answer is "granted", "denied" or "prompt", at once.
	Answer func(site, kind string) string
	// Using notes that a page of the site uses the camera or the microphone. stop
	// ends that, and what is returned is called when it has ended.
	Using func(site, kind string, stop func()) (ended func())
	// Clipboard reads the text on the clipboard, for a site that may.
	Clipboard func(ctx context.Context) string
	// PickColor has the person pick a color of what the window shows, until ctx ends. nil:
	// it can't be done.
	PickColor func(ctx context.Context) (c color.NRGBA, ok bool)
	// Notify shows a desktop notification, for a site that may.
	Notify func(title, body string)
}

// asks is what a document may ask for: under the name of the page in the
// address bar, also from a frame, which may only what its page lets it.
type asks struct {
	Permissions
	site string
	may  func(kind string) bool // nil: everything
	lent *lent                  // by clients of the developer tools
	at   string                 // SiteOf the page in the address bar
	safe bool                   // the page is a secure context: only such a one gets a device

	// asking is what the contexts of the document have of it, until end: some of
	// what is made with them stays longer than the document and its window.
	asking *atomic.Pointer[asks]
	open   atomic.Int32 // the questions that wait for the person
}

// of is the part of a that the document of f in n has.
func (a *asks) of(p *Page, n *dom.Node, f *frame) *asks {
	if a == nil {
		return nil
	}
	own, attr, page, at := !sandboxed(n) && !p.opaque && f.src.origin == p.origin, n.Get("allow"), p.origin, f.src.origin
	return &asks{Permissions: a.Permissions, site: a.site, lent: a.lent, at: a.at, may: func(kind string) bool {
		if a.may != nil && !a.may(kind) {
			return false
		}
		if allows(attr, kind, page, at, own) {
			return true
		}
		return (kind == LocalNetwork || kind == LoopbackNetwork) && allows(attr, "local-network-access", page, at, false)
	}, safe: p.secure && f.src.secure()}
}

// denies reports whether the document can't have kind, whoever is asked.
func (a *asks) denies(kind string) bool {
	return a.may != nil && !a.may(kind) || (kind == Camera || kind == Microphone || kind == ClipboardRead || kind == Notifications) && !a.safe
}

func (a *asks) ask(ctx context.Context, kinds ...string) bool {
	if a == nil {
		return false
	}
	var left []string
	for _, k := range kinds {
		if a.denies(k) {
			return false
		}
		switch a.borrowed(k) {
		case "granted":
			continue
		case "denied":
			return false
		}
		left = append(left, k)
	}
	if len(left) == 0 {
		return true
	}
	if a.Ask == nil || a.site == "" {
		return false
	}
	a.open.Add(1)
	defer a.open.Add(-1)
	return a.Ask(ctx, a.site, left...)
}

func (a *asks) answer(kind string) string {
	if s := a.borrowed(kind); s != "" && !a.denies(kind) {
		return s
	}
	switch {
	case a == nil || a.Answer == nil || a.site == "":
		return "prompt"
	case a.denies(kind):
		return "denied"
	}
	return a.Answer(a.site, kind)
}

// withAsk is ctx for the loads of a document, which may ask for the network.
func (a *asks) withAsk(ctx context.Context) context.Context {
	if a == nil || a.Ask == nil {
		return fetch.WithAsk(ctx, nil)
	}
	asking := new(atomic.Pointer[asks])
	asking.Store(a)
	a.asking = asking
	return fetch.WithAsk(ctx, func(ctx context.Context, space string) bool { return asking.Load().ask(ctx, space+"-network") })
}

// end is for a document that is closed: nobody asks for it any more.
func (a *asks) end() {
	if a != nil && a.asking != nil {
		a.asking.Store(nil)
	}
}
