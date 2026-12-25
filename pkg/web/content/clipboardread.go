package content

import "context"

// ClipboardRead is what a site must be allowed for navigator.clipboard.readText
// and read. What the person pastes with the keys or a menu needs no question.
const ClipboardRead = "clipboard-read"

// readClipboard asks the person, unless they have answered, and gives the text on
// the clipboard to the script's promise id.
func (p *Page) readClipboard(id int) {
	p.spawn(func(context.Context) {
		ctx := p.ctxOrBG()
		text, why := "", ""
		if !p.asks.ask(ctx, ClipboardRead) {
			why = "Read permission denied."
		} else if p.asks.Clipboard != nil {
			text = p.asks.Clipboard(ctx)
		}
		p.post(func() { _, _ = p.Runtime.Call("__clipboardRead", id, text, why) })
	})
}
