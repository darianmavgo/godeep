package content

import "godeep/pkg/web/fetch"

// Answer is the head of the answer that brought the document, or nil. It is for
// the developer tools, and not to be changed.
func (p *Page) Answer() *fetch.Response { return p.answer }

// Tab is what p's requests have in common with those of the other pages of its tab, its
// frames and its workers.
func (p *Page) Tab() *fetch.Tab { return fetch.TabOf(p.ctxOrBG()) }
