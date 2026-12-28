package devtools

import (
	"cmp"
	"errors"

	"golang.org/x/text/language"
)

// What a client does to the page as a whole: its text, its life, the fonts it is in
// (InspectorPageAgent and PageHandler).

func init() { Join("Page", newPageLife) }

// Closer is a Target that can be closed, after its page has been asked.
type Closer interface{ Close() }

type pageLife struct{ s *Session }

func newPageLife(s *Session) Part {
	l := &pageLife{s: s}
	return Part{
		Commands: Commands{
			"setDocumentContent":   l.write,
			"setWebLifecycleState": l.state,
			"close":                l.end,
			"generateTestReport":   l.report,
			"setFontFamilies":      l.families,
			"setFontSizes":         l.sizes,
			"disable":              func(*Call) (any, error) { l.reset(); return nil, nil },
		},
		Close: l.reset,
	}
}

func (l *pageLife) reset() {
	d := l.s.device
	if d == nil || d.now.TextSize == 0 && d.now.FixedSize == 0 && d.now.Families == nil {
		return
	}
	d.now.TextSize, d.now.FixedSize, d.now.Families = 0, 0, nil
	d.apply()
}

func (l *pageLife) write(c *Call) (any, error) {
	var in struct {
		FrameID string `json:"frameId"`
		HTML    string `json:"html"`
	}
	if err := cmp.Or(need(c, "frameId"), need(c, "html"), c.Bind(&in)); err != nil {
		return nil, err
	}
	p := l.s.pageOf(in.FrameID)
	if p == nil {
		return nil, errors.New("No frame for given id found")
	}
	return nil, p.SetContent(in.HTML)
}

func (l *pageLife) state(c *Call) (any, error) {
	var in struct {
		State string `json:"state"`
	}
	if err := cmp.Or(need(c, "state"), c.Bind(&in)); err != nil {
		return nil, err
	}
	if c.Page == nil {
		return nil, errNoPage
	}
	switch in.State {
	case "frozen":
		c.Page.SetHidden(true)
		c.Page.Freeze(true)
	case "active":
		c.Page.Freeze(false)
	default:
		return nil, errors.New("Unidentified lifecycle state")
	}
	return nil, nil
}

func (l *pageLife) end(c *Call) (any, error) {
	if t, ok := l.s.target.(Closer); ok {
		t.Close()
	} else if c.Page != nil {
		c.Page.AskLeave()
	}
	return nil, nil
}

func (l *pageLife) report(c *Call) (any, error) {
	var in struct {
		Message string `json:"message"`
	}
	if err := cmp.Or(need(c, "message"), c.Bind(&in)); err != nil {
		return nil, err
	}
	if c.Page == nil {
		return nil, errNoPage
	}
	return nil, c.Page.TestReport(in.Message)
}

type fontFamilies struct {
	Standard, Fixed, Serif, SansSerif, Cursive, Fantasy, Math *string
}

func (l *pageLife) families(c *Call) (any, error) {
	var in struct {
		Families   fontFamilies `json:"fontFamilies"`
		ForScripts []struct {
			Script   string       `json:"script"`
			Families fontFamilies `json:"fontFamilies"`
		} `json:"forScripts"`
	}
	if err := cmp.Or(need(c, "fontFamilies"), c.Bind(&in)); err != nil {
		return nil, err
	}
	d := l.s.device
	if d.now.Families != nil {
		return nil, errors.New("Font families can only be set once")
	}
	for _, f := range in.ForScripts {
		if _, err := language.ParseScript(f.Script); err != nil {
			return nil, invalid("Invalid script name: %s", f.Script)
		}
		return nil, errors.New(c.Method + ": Gomium can't set the fonts of one script yet")
	}
	is := map[string]string{}
	f := in.Families
	for name, v := range map[string]*string{"": f.Standard, "monospace": f.Fixed, "serif": f.Serif, "sans-serif": f.SansSerif, "cursive": f.Cursive, "fantasy": f.Fantasy, "math": f.Math} {
		if v != nil {
			is[name] = *v
		}
	}
	d.now.Families = is
	d.apply()
	return nil, nil
}

func (l *pageLife) sizes(c *Call) (any, error) {
	var in struct {
		Sizes struct{ Standard, Fixed *int } `json:"fontSizes"`
	}
	if err := cmp.Or(need(c, "fontSizes"), c.Bind(&in)); err != nil {
		return nil, err
	}
	d := l.s.device
	if v := in.Sizes.Standard; v != nil {
		d.now.TextSize = *v
	}
	if v := in.Sizes.Fixed; v != nil {
		d.now.FixedSize = *v
	}
	d.apply()
	return nil, nil
}
