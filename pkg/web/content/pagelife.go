package content

import "github.com/darianmavgo/gomium/web/dom"

// SetContent has html take the place of all that is in the document, as document.write
// does after document.open.
func (p *Page) SetContent(html string) error {
	if err := p.EnsureJS(); err != nil {
		return err
	}
	_, err := p.Runtime.Call("__writeAll", html)
	p.Changed()
	return err
}

// Freeze stops the timers of the page and its frames, or lets them go on, and tells
// their scripts.
func (p *Page) Freeze(on bool) {
	if p == nil || p.frozen == on {
		return
	}
	if !on {
		p.frozen = false
	}
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__freezes", on)
	}
	p.frozen = on
	p.eachFrame(func(_ *dom.Node, f *Page) { f.Freeze(on) })
}

// TestReport gives the page's ReportingObservers a report that says message.
func (p *Page) TestReport(message string) error {
	if p.Runtime == nil { // nobody hears of it
		return nil
	}
	_, err := p.Runtime.Call("__report", "test", p.URL, "TestReportBody", map[string]any{"message": message})
	return err
}
