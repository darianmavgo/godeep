package devtools

// The fold of a phone with two screens and what the camera takes of a screen, which the
// device toolbar draws over the page.

// screenPart is one of them, as the overlay's page draws it.
type screenPart struct {
	path          []any
	fill, outline *rgba
}

func (p *screenPart) highlight() obj {
	one := obj{"path": p.path, "fillColor": p.fill.text()}
	if p.outline != nil {
		one["outlineColor"] = p.outline.text()
	}
	return obj{"paths": []obj{one}, "showRulers": false, "showExtensionLines": false, "showAccessibilityInfo": true, "colorFormat": "hex"}
}

func (o *Overlay) setHinge(c *Call) (any, error) {
	var in struct {
		HingeConfig *struct {
			Rect                       struct{ X, Y, Width, Height float64 }
			ContentColor, OutlineColor *rgba
		}
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.HingeConfig == nil {
		o.setPart(&o.hinge, nil)
		return nil, nil
	}
	r := in.HingeConfig.Rect
	x, y, w, h := int(r.X), int(r.Y), int(r.Width), int(r.Height)
	if min(x, y, w, h) < 0 {
		return nil, &Error{Code: invalidParams, Message: "Invalid hinge rectangle."}
	}
	fill := in.HingeConfig.ContentColor
	if fill == nil {
		fill = &rgba{R: 38, G: 38, B: 38}
	}
	o.setPart(&o.hinge, &screenPart{[]any{"M", x, y, "L", x + w, y, "L", x + w, y + h, "L", x, y + h, "Z"}, fill, in.HingeConfig.OutlineColor})
	return nil, nil
}

func (o *Overlay) setCutout(c *Call) (any, error) {
	var in struct {
		DisplayCutoutConfig *struct {
			Shape                                                  *string
			Rect                                                   *struct{ X, Y, Width, Height float64 }
			ContentColor                                           *rgba
			BorderRadius, UpperRadius, LowerRadius, Cx, Cy, Radius *float64
		}
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	d := in.DisplayCutoutConfig
	if d == nil {
		o.setPart(&o.cutout, nil)
		return nil, nil
	}
	for _, one := range []struct {
		name string
		have bool
	}{{"shape", d.Shape != nil}, {"rect", d.Rect != nil}} {
		if !one.have {
			return nil, &Error{Code: invalidParams, Message: "Invalid parameters", Data: "Failed to deserialize params.displayCutoutConfig." + one.name + " - BINDINGS: mandatory field missing"}
		}
	}
	shape := *d.Shape
	bad := func(why string) (any, error) { return nil, &Error{Code: invalidParams, Message: why} }
	least := 0
	whole := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		least = min(least, int(*v))
		return float64(int(*v))
	}
	x, y, w, h := whole(&d.Rect.X), whole(&d.Rect.Y), whole(&d.Rect.Width), whole(&d.Rect.Height)
	round, upper, lower := whole(d.BorderRadius), whole(d.UpperRadius), whole(d.LowerRadius)
	cx, cy, r := whole(d.Cx), whole(d.Cy), whole(d.Radius)
	switch shape {
	case "pill", "notch", "circle", "rectangle":
	default:
		return bad("Unsupported display cutout shape.")
	}
	switch {
	case least < 0:
		return bad("Invalid display cutout geometry.")
	case shape == "pill" && d.BorderRadius == nil:
		return bad("Pill display cutout requires borderRadius.")
	case shape == "notch" && (d.UpperRadius == nil || d.LowerRadius == nil):
		return bad("Notch display cutout requires upperRadius and lowerRadius.")
	case shape == "circle" && (d.Cx == nil || d.Cy == nil || d.Radius == nil):
		return bad("Circle display cutout requires cx, cy, and radius.")
	}
	part := &screenPart{fill: d.ContentColor}
	if part.fill == nil {
		part.fill = &rgba{}
	}
	if shape == "circle" {
		k := r * 0.5522847498
		part.path = []any{"M", cx + r, cy,
			"C", cx + r, cy + k, cx + k, cy + r, cx, cy + r,
			"C", cx - k, cy + r, cx - r, cy + k, cx - r, cy,
			"C", cx - r, cy - k, cx - k, cy - r, cx, cy - r,
			"C", cx + k, cy - r, cx + r, cy - k, cx + r, cy, "Z"}
	} else {
		if shape == "pill" {
			upper, lower = round, round
		}
		upper, lower = min(upper, w/2, h/2), min(lower, w/2, h/2)
		right, bottom := x+w, y+h
		part.path = []any{"M", x + upper, y, "L", right - upper, y, "Q", right, y, right, y + upper,
			"L", right, bottom - lower, "Q", right, bottom, right - lower, bottom,
			"L", x + lower, bottom, "Q", x, bottom, x, bottom - lower,
			"L", x, y + upper, "Q", x, y, x + upper, y, "Z"}
	}
	o.setPart(&o.cutout, part)
	return nil, nil
}

func (o *Overlay) setPart(which **screenPart, p *screenPart) {
	if *which == nil && p == nil {
		return
	}
	*which = p
	o.changed()
}

// drawParts is for when the overlay's page is the one with highlights.
func (o *Overlay) drawParts() {
	for _, p := range []*screenPart{o.hinge, o.cutout} {
		if p != nil {
			o.draws.do("drawHighlight", p.highlight())
		}
	}
}
