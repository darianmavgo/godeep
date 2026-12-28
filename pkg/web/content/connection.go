package content

import "godeep/pkg/web/fetch"

// Answer is the head of the answer that brought the document, or nil. It is for
// the developer tools, and not to be changed.
func (p *Page) Answer() *fetch.Response { return p.answer }

// Came is the answer that p was made from, with its body, or nil while that isn't all there.
func (p *Page) Came() *fetch.Response {
	in := p.incoming
	if in == nil {
		return p.answer
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.ended || in.err != nil {
		return nil
	}
	return in.res
}
