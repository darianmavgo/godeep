package content

import (
	"net/url"
	"slices"

	"godeep/pkg/web/fetch"
)

// Issue is something about a page that the developer tools list under Issues. One
// of its fields says what kind it is.
type Issue struct {
	Violation *fetch.Violation // of a content security policy
	CORS      error            // why another site's answer at URL may not be read
	Mixed     string           // what an https page asked for at URL over http, as a destination of Fetch

	URL      string
	Upgraded bool // Mixed is loaded over https instead; else it is blocked
	Page     string
	Origin   string
}

const maxIssues = 1000 // InspectorIssueStorage

// issues are those of a page and its workers; guarded by devtoolsMu.
type issues struct {
	list []Issue
	told map[int]func(Issue)
	next int
}

// WatchIssues returns the issues there have been, and has fn called with each new
// one until stop is. That may be on any goroutine, and fn must not call the page.
func (p *Page) WatchIssues(fn func(Issue)) (before []Issue, stop func()) {
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if p.issues.told == nil {
		p.issues.told = map[int]func(Issue){}
	}
	id := p.issues.next
	p.issues.next++
	p.issues.told[id] = fn
	return slices.Clone(p.issues.list), func() {
		p.devtoolsMu.Lock()
		defer p.devtoolsMu.Unlock()
		delete(p.issues.told, id)
	}
}

func (p *Page) addIssue(i Issue) {
	if p = p.tells(); p == nil {
		return
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if len(p.issues.list) == maxIssues {
		p.issues.list = slices.Delete(p.issues.list, 0, 1)
	}
	p.issues.list = append(p.issues.list, i)
	for _, fn := range p.issues.told {
		fn(i)
	}
}

func (p *Page) mixedIssue(page, at *url.URL, dest string, upgraded bool) {
	p.addIssue(Issue{Mixed: dest, URL: at.String(), Page: page.String(), Upgraded: upgraded})
}
