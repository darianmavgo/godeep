package content

import "godeep/pkg/web/fetch"

// Answer is the head of the answer that brought the document, or nil. It is for
// the developer tools, and not to be changed.
func (p *Page) Answer() *fetch.Response { return p.answer }
