package v8

import (
	"math"
	"math/big"
	"slices"
	"strings"

	"godeep/pkg/web/v8/temporal"
	"godeep/pkg/web/v8/value"
)

// durationFormat is an Intl.DurationFormat. styles and always are by unit, in
// the order of tDurationFields. A style is long, short, narrow, numeric,
// 2-digit or, for what is written as a fraction of the unit before, fractional.
type durationFormat struct {
	loc       localeTag
	nu, style string
	styles    [10]string
	always    [10]bool
	frac      int // -1 if as many digits as there are
}

const (
	unitHours   = 4
	unitMinutes = 5
	unitSeconds = 6
)

func (iso *Isolate) newDurationFormat(ctx Ctx, locales, opts V) (*durationFormat, error) {
	t, err := iso.resolveLocale(ctx, locales)
	if err != nil {
		return nil, err
	}
	o, err := iso.getOptions(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	o.str("localeMatcher", "", "lookup", "best fit")
	nu := o.typ("numberingSystem")
	f := &durationFormat{loc: t}
	f.nu = f.loc.numbering(nu)
	f.style = o.str("style", "short", "long", "short", "narrow", "digital")
	prev := ""
	for i, unit := range tDurationFields {
		allowed := []string{"long", "short", "narrow", "numeric", "2-digit"}
		if i < unitHours {
			allowed = allowed[:3]
		} else if i > unitSeconds {
			allowed = allowed[:4]
		}
		joined := prev == "numeric" || prev == "2-digit" || prev == "fractional"
		style, display := o.str(unit, "", allowed...), "always"
		if style == "" {
			switch {
			case f.style == "digital":
				if style = "numeric"; i < unitHours {
					style = "short"
				}
				if i < unitHours || i > unitSeconds {
					display = "auto"
				}
			case joined:
				if style = "numeric"; i != unitMinutes && i != unitSeconds {
					display = "auto"
				}
			default:
				style, display = f.style, "auto"
			}
		}
		if style == "numeric" && i > unitSeconds {
			style, display = "fractional", "auto"
		}
		display = o.str(unit+"Display", display, "auto", "always")
		if o.err != nil {
			return nil, o.err
		}
		if style == "fractional" && display == "always" ||
			prev == "fractional" && style != "fractional" ||
			joined && style != "fractional" && style != "numeric" && style != "2-digit" {
			return nil, iso.throw("RangeError", "Invalid object : %s", "[object Object]")
		}
		if (prev == "numeric" || prev == "2-digit") && (i == unitMinutes || i == unitSeconds) {
			style = "2-digit"
		}
		f.styles[i], f.always[i], prev = style, display == "always", style
	}
	f.frac = o.num("fractionalDigits", 0, 9, -1)
	return f, o.err
}

// separator is what stands between hours, minutes and seconds.
func (f *durationFormat) separator() string {
	switch s := (&numFormat{loc: f.loc, nu: f.nu}).symbol("timeSeparator"); s {
	case ".", "\uff1a", "\u066b":
		return s
	}
	return ":"
}

// parts formats a duration, and says for each part which unit it is of.
func (f *durationFormat) parts(d temporal.Duration) (l []part, units []string) {
	var groups [][]part
	var of [][]string
	signed := false // the sign goes on the first number only
	negative := d.Sign() < 0
	add := func(i int, v V, joined, fraction bool) {
		nf := &numFormat{loc: f.loc, nu: f.nu, style: "unit", grouping: "auto", notation: "standard", rounding: "halfExpand",
			priority: "auto", zeros: "auto", sign: "auto", increment: 1, minInt: 1}
		if signed {
			nf.sign = "never"
		}
		signed = true
		if fraction {
			nf.rounding, nf.maxFrac = "trunc", 9
			if f.frac >= 0 {
				nf.minFrac, nf.maxFrac = f.frac, f.frac
			}
		}
		unit := strings.TrimSuffix(tDurationFields[i], "s")
		switch f.styles[i] {
		case "2-digit":
			nf.style, nf.grouping, nf.minInt = "decimal", "false", 2
		case "numeric":
			nf.style, nf.grouping = "decimal", "false"
		default:
			nf.unit, nf.unitDisp = unit, f.styles[i]
		}
		p := nf.parts(v)
		u := slices.Repeat([]string{unit}, len(p))
		if n := len(groups) - 1; joined && n >= 0 {
			groups[n] = append(append(groups[n], part{"literal", f.separator()}), p...)
			of[n] = append(append(of[n], ""), u...)
			return
		}
		groups, of = append(groups, p), append(of, u)
	}
	clock := func(i int) bool { return f.styles[i] == "numeric" || f.styles[i] == "2-digit" }
	for i := range d {
		// What the smaller units are a fraction of takes them in.
		if i >= unitSeconds && i < len(d)-1 && f.styles[i+1] == "fractional" {
			ns := new(big.Int)
			for j := i; j < len(d); j++ {
				x, _ := big.NewFloat(d[j]).Int(nil)
				ns.Add(ns.Mul(ns, big.NewInt(1000)), x)
			}
			if ns.Sign() != 0 || f.always[i] {
				digits := (len(d) - 1 - i) * 3
				s := new(big.Int).Abs(ns).String()
				if len(s) <= digits {
					s = strings.Repeat("0", digits+1-len(s)) + s
				}
				s = s[:len(s)-digits] + "." + s[len(s)-digits:]
				if ns.Sign() < 0 {
					s = "-" + s
				}
				add(i, str(s), clock(i), true)
			}
			break
		}
		need := i == unitMinutes && clock(unitHours) && (f.always[unitHours] || d[unitHours] != 0) &&
			(f.always[unitSeconds] || d[6] != 0 || d[7] != 0 || d[8] != 0 || d[9] != 0)
		if d[i] == 0 && !f.always[i] && !need {
			continue
		}
		v := d[i] + 0
		if v == 0 && negative {
			v = math.Copysign(0, -1)
		}
		joined := i == unitMinutes && clock(unitHours) && clock(i) || i == unitSeconds && clock(i)
		add(i, value.FromNumber(v), joined, false)
	}
	list := f.style
	if list == "digital" {
		list = "short"
	}
	// The texts tell the list which words to use between them.
	texts := make([]string, len(groups))
	for i, g := range groups {
		texts[i] = joinPartList(g)
	}
	n := 0
	for _, p := range listText(f.loc.data(), "unit", list, texts) {
		if p.typ == "element" {
			l, units = append(l, groups[n]...), append(units, of[n]...)
			n++
		} else if p.val != "" {
			l, units = append(l, p), append(units, "")
		}
	}
	return l, units
}

func (iso *Isolate) installDurationFormat(class intlClass, rec func(kv ...any) V) {
	p, this := class("DurationFormat", 0, false, func(ctx Ctx, a []V) (any, error) {
		return iso.newDurationFormat(ctx, arg(a, 0), arg(a, 1))
	})
	parts := func(ctx Ctx, name string, on V, a []V) ([]part, []string, error) {
		x, err := this(name, on)
		if err != nil {
			return nil, nil, err
		}
		d, err := iso.toDuration(ctx, arg(a, 0))
		if err != nil {
			return nil, nil, iso.temporalErr(err)
		}
		l, units := x.(*durationFormat).parts(d)
		return l, units, nil
	}
	iso.method(p, "format", 1, func(ctx Ctx, on V, a []V) (V, error) {
		l, _, err := parts(ctx, "format", on, a)
		return str(joinPartList(l)), err
	})
	iso.method(p, "formatToParts", 1, func(ctx Ctx, on V, a []V) (V, error) {
		l, units, err := parts(ctx, "formatToParts", on, a)
		return iso.partsArray(l, func(o *value.Object, i int) {
			if units[i] != "" {
				o.Set("unit", str(units[i]))
			}
		}), err
	})
	iso.method(p, "resolvedOptions", 0, func(_ Ctx, on V, _ []V) (V, error) {
		x, err := this("resolvedOptions", on)
		if err != nil {
			return V{}, err
		}
		f := x.(*durationFormat)
		kv := []any{"locale", f.loc.resolved("nu"), "numberingSystem", f.nu, "style", f.style}
		for i, unit := range tDurationFields {
			style, display := f.styles[i], "auto"
			if style == "fractional" {
				style = "numeric"
			}
			if f.always[i] {
				display = "always"
			}
			kv = append(kv, unit, style, unit+"Display", display)
		}
		if f.frac >= 0 {
			kv = append(kv, "fractionalDigits", f.frac)
		}
		return rec(kv...), nil
	})
}
