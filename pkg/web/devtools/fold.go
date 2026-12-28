package devtools

import (
	"cmp"

	"godeep/pkg/web/content"
)

// Devices with a fold or a hinge, for the device toolbar (Chromium's display_feature.cc).

func init() {
	Join("Emulation", func(s *Session) Part {
		return Part{Commands: Commands{
			"setDisplayFeaturesOverride":   func(c *Call) (any, error) { return s.device.creases(c) },
			"clearDisplayFeaturesOverride": func(*Call) (any, error) { return nil, s.device.crease(nil) },
		}}
	})
}

type displayFeature struct {
	Orientation string `json:"orientation"`
	Offset      int    `json:"offset"`
	MaskLength  int    `json:"maskLength"`
}

// in is f in a view of that size, for a page.
func (f *displayFeature) in(w, h int) (*content.Crease, error) {
	upright := f.Orientation == "vertical"
	end := f.Offset + f.MaskLength
	switch {
	case !upright && f.Orientation != "horizontal":
		return nil, invalid("Invalid display feature orientation type")
	case w == 0 && h == 0:
		return nil, invalid("Cannot specify a display feature with zero width and height")
	case f.Offset < 0 || f.MaskLength < 0:
		return nil, invalid("Negative display feature parameters")
	case upright && end > w:
		return nil, invalid("Display feature viewport segments outside screen width")
	case !upright && end > h:
		return nil, invalid("Display feature viewport segments outside screen height")
	}
	return &content.Crease{Upright: upright, At: f.Offset, End: end}, nil
}

func (e *emulation) creases(c *Call) (any, error) {
	var a struct {
		Features []displayFeature `json:"features"`
	}
	if err := need(c, "features"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if len(a.Features) > 1 {
		return nil, invalid("Only one display feature is supported")
	}
	if len(a.Features) == 0 {
		return nil, invalid("At least one display feature is required")
	}
	w, h, ok := e.s.Page().ViewSize()
	if !ok {
		w, h, _, _ = e.s.Page().Viewport()
	}
	to, err := a.Features[0].in(int(cmp.Or(e.now.Width, w)), int(cmp.Or(e.now.Height, h)))
	if err != nil {
		return nil, err
	}
	return nil, e.crease(to)
}

func (e *emulation) crease(to *content.Crease) error {
	if e.now.Crease != to {
		e.now.Crease = to
		e.apply()
	}
	return nil
}
