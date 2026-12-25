package forms

import (
	"math/big"
	"regexp"
	"strings"

	"golang.org/x/net/idna"

	"godeep/pkg/web/dom"
)

var (
	aNumber = regexp.MustCompile(`^-?(\d+(\.\d+)?|\.\d+)([eE][-+]?\d+)?$`)
	aColor  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	hosts   = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.StrictDomainName(true))
)

// AsColor writes a CSS colour as #rrggbb. Package css, which imports this one,
// sets it before anything runs.
var AsColor func(s string) (string, bool)

// Clean is the value of the input n as scripts and sites get it: what doesn't
// fit the type is left out, though the field may show it.
func Clean(n *dom.Node) string {
	v := n.Get("value")
	switch Type(n) {
	case "number":
		if n.State&dom.Typed != 0 { // more may follow
			v = strings.TrimSuffix(v, ".")
		}
		if _, ok := number(v); !ok {
			return ""
		}
	case "range":
		return RangeOf(n).text("range", Slid(n))
	case "date", "month", "week", "time", "datetime-local":
		return cleanDate(Type(n), v)
	case "color":
		if aColor.MatchString(v) {
			return strings.ToLower(v)
		}
		if AsColor != nil && v != "" {
			if c, ok := AsColor(v); ok {
				return c
			}
		}
		return "#000000"
	case "url":
		return strings.Trim(oneLine(v), " \t\f")
	case "email":
		typed := n.State&dom.Typed != 0 || !n.Holds("value")
		if !n.HasAttr("multiple") {
			return plainAddress(oneLine(v), typed)
		}
		l := strings.Split(oneLine(v), ",")
		for i := range l {
			l[i] = plainAddress(l[i], typed)
		}
		return strings.Join(l, ",")
	case "text", "search", "tel", "password":
		return oneLine(v)
	}
	return v
}

// Slid is where the slider n is.
func Slid(n *dom.Node) *big.Rat {
	r := RangeOf(n)
	x, ok := Number("range", n.Get("value"))
	if !ok {
		x = r.Min
		if r.Max.Cmp(r.Min) > 0 {
			x = new(big.Rat).Add(r.Min, r.Max)
			x.Mul(x, big.NewRat(1, 2))
		}
	}
	return r.Near(x)
}

// plainAddress is an email address without spaces around it and with its host
// in ASCII, if it is one then and was typed or in the markup: what a script sets stays.
func plainAddress(v string, typed bool) string {
	v = strings.Trim(v, " \t\f")
	local, host, ok := strings.Cut(v, "@")
	if !ok || !typed || strings.IndexFunc(host, func(c rune) bool { return c >= 0x80 }) < 0 {
		return v
	}
	if s, err := hosts.ToASCII(host); err == nil && isAddress(local+"@"+s) {
		return local + "@" + s
	}
	return v
}

func oneLine(v string) string {
	if !strings.ContainsAny(v, "\r\n") {
		return v
	}
	return strings.NewReplacer("\r", "", "\n", "").Replace(v)
}

// Typeable is what of s a number field takes from the keyboard.
func Typeable(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || strings.ContainsRune("+-.eE", r) {
			return r
		}
		return -1
	}, s)
}
