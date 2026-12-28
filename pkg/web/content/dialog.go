package content

import (
	"context"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// The dialogs of a page: alert, confirm and prompt. A script stands still until
// its dialog is answered (third_party/blink/renderer/core/frame/local_dom_window.cc,
// content/browser/web_contents/web_contents_impl.cc).

// Dialog is one that a script wants shown.
type Dialog struct {
	Kind     string // alert, confirm or prompt
	Message  string
	Text     string // what stands in the field of a prompt at first
	Site     string // the origin of the document it is from; "": one without a name to show
	Embedded bool   // the document is in a page of another origin
}

// DialogAnswer is what came of one.
type DialogAnswer struct {
	OK   bool
	Text string // of a prompt
	Warn string // for the console: why nobody saw it
}

// DialogFunc shows a dialog and waits for the answer, or for the end of ctx.
type DialogFunc func(ctx context.Context, d Dialog) DialogAnswer

// dialogs is what a document has to do with them.
type dialogs struct {
	*tabDialogs
	forbidden bool   // by a sandbox
	from      string // the document's origin, or if it has none, that of whoever made it
}

// tabDialogs is shared by a page and all frames in it.
type tabDialogs struct {
	show DialogFunc
	page *Page
	site string // dialogs.from of the page
	data bool   // the page is at a data: address, and nobody is named
	// The event that tells of the end of a page, while it is dispatched.
	ending atomic.Pointer[string]
}

// dialogsOf are those of p, a document at u.
func (p *Page) dialogsOf(opt *Options, u *url.URL) dialogs {
	d := opt.dialogs // from is of the document around it
	for _, o := range []string{opt.origin, fetch.Origin(u)} {
		if strings.HasPrefix(o, "http:") || strings.HasPrefix(o, "https:") || strings.HasPrefix(o, "devtools:") {
			d.from = o
			break
		}
	}
	if d.tabDialogs == nil {
		d.tabDialogs = &tabDialogs{show: opt.Dialog, page: p, site: d.from, data: u.Scheme == "data"}
	}
	return d
}

// modalsForbidden reports whether the sandbox of n forbids dialogs.
func modalsForbidden(n *dom.Node) bool {
	return n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-modals")
}

// during says that the event is dispatched, until what it returns is called:
// no dialog is shown then.
func (d dialogs) during(event string) func() {
	if d.tabDialogs == nil {
		return func() {}
	}
	before := d.ending.Swap(&event)
	return func() { d.ending.Store(before) }
}

// longestDialog is how much of a message goes to the window (TruncateDialogMessage).
const longestDialog = 10 * 1024

// dialog shows a dialog for a script of the document and waits.
func (p *Page) dialog(kind, message, text string) DialogAnswer {
	d := p.dialogs
	if d.tabDialogs == nil {
		return DialogAnswer{}
	}
	if d.forbidden {
		p.AddNote(FromSecurity, "error", "Ignored call to '"+kind+"()'. The document is sandboxed, and the 'allow-modals' keyword is not set.")
		return DialogAnswer{}
	}
	if event := d.ending.Load(); event != nil {
		said := "Blocked " + kind
		if message != "" {
			said += "('" + message + "')"
		}
		p.AddConsole("error", said+" during "+*event+".")
		return DialogAnswer{}
	}
	// A document without an origin may: it can't pass for another.
	if !p.opaque && p != d.page && !strings.EqualFold(p.origin, d.page.origin) {
		d.page.AddConsole("warn", "A different origin subframe tried to create a JavaScript dialog. This is no longer allowed and was blocked. See https://www.chromestatus.com/feature/5148698084376576 for more details.")
		return DialogAnswer{}
	}
	if d.show == nil { // nobody to see it
		p.AddConsole("log", "["+kind+"] "+message)
		return DialogAnswer{}
	}
	ask := Dialog{Kind: kind, Message: cutDialog(message), Text: cutDialog(text), Site: d.from, Embedded: !strings.EqualFold(d.from, d.site)}
	if d.data {
		ask.Site = ""
	}
	d.page.dropFullscreen() // whose dialog it is has to be seen
	a := d.show(p.ctxOrBG(), ask)
	if a.Warn != "" {
		p.AddConsole("warn", a.Warn)
	}
	return a
}

func cutDialog(s string) string {
	if len(s) > longestDialog {
		if r := []rune(s); len(r) > longestDialog {
			s = string(r[:longestDialog])
		}
	}
	return strings.ReplaceAll(s, "\r\n", "\n")
}
