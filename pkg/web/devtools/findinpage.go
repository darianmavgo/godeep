package devtools

import (
	"cmp"
	"errors"

	"godeep/pkg/web/content"
)

// FindInPage (Chromium's find_in_page_handler.cc).

func init() {
	Register("FindInPage", func(s *Session) Part {
		f := &finder{s: s}
		return Part{
			Commands: Commands{
				"findFirst": f.first,
				"findNext":  func(c *Call) (any, error) { return f.step(c, 1) },
				"findPrev":  func(c *Call) (any, error) { return f.step(c, -1) },
				"stop":      func(*Call) (any, error) { f.stop(); return nil, nil },
			},
			Page:  func(*content.Page) { f.query = "" },
			Close: f.stop,
		}
	})
}

type finder struct {
	s     *Session
	query string
}

func (f *finder) first(c *Call) (any, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := cmp.Or(need(c, "query"), c.Bind(&in)); err != nil {
		return nil, err
	}
	if in.Query == "" {
		return nil, invalid("query must not be empty")
	}
	if c.Page == nil {
		return nil, errors.New("No renderer associated with this target")
	}
	f.query = in.Query
	return nil, c.Page.Find(f.query, 1)
}

func (f *finder) step(c *Call, by int) (any, error) {
	if f.query == "" {
		return nil, errors.New("No active find session; call FindFirst() first")
	}
	return nil, c.Page.Find(f.query, by)
}

func (f *finder) stop() {
	if f.query != "" && f.s.page != nil {
		_ = f.s.page.Find("", 0)
	}
	f.query = ""
}
