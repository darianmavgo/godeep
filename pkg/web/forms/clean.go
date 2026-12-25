package forms

import (
	"math"
	"regexp"
	"strings"

	"godeep/pkg/web/dom"
)

var (
	aNumber = regexp.MustCompile(`^-?(\d+(\.\d+)?|\.\d+)([eE][-+]?\d+)?$`)
	aColor  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// Clean is the value of the input n as scripts and sites get it: what doesn't
// fit the type is left out, though the field may show it. Of sliders
// it says nothing: package layout knows them.
func Clean(n *dom.Node) string {
	v := n.Get("value")
	switch Type(n) {
	case "number":
		if n.State&dom.Typed != 0 { // more may follow
			v = strings.TrimSuffix(v, ".")
		}
		if _, ok := number(v); !ok || !aNumber.MatchString(v) {
			return ""
		}
	case "date", "month", "week", "time", "datetime-local":
		v = strings.TrimSpace(v)
		if l := DateValues(Type(n), v); len(l) == 0 || l[0] < 0 {
			return ""
		}
		if Type(n) == "datetime-local" {
			return strings.Replace(v, " ", "T", 1)
		}
	case "color":
		if !aColor.MatchString(v) {
			return "#000000"
		}
		return strings.ToLower(v)
	case "url":
		return strings.Trim(oneLine(v), " \t\f")
	case "email":
		if !n.HasAttr("multiple") {
			return strings.Trim(oneLine(v), " \t\f")
		}
		l := strings.Split(oneLine(v), ",")
		for i := range l {
			l[i] = strings.Trim(l[i], " \t\f")
		}
		return strings.Join(l, ",")
	case "text", "search", "tel", "password":
		return oneLine(v)
	}
	return v
}

func oneLine(v string) string {
	if !strings.ContainsAny(v, "\r\n") {
		return v
	}
	return strings.NewReplacer("\r", "", "\n", "").Replace(v)
}

// Step is the value of a number field after an arrow key: the next that its
// step allows, up or down. ok is false if there is none.
func Step(n *dom.Node, up bool) (v string, ok bool) {
	by, has := number(n.Get("step"))
	if !has || by <= 0 {
		by = 1
	}
	lo, hasLo := number(n.Get("min"))
	hi, hasHi := number(n.Get("max"))
	if hasLo && hasHi && hi < lo {
		return "", false
	}
	base := lo // 0 without a least value
	was, _ := number(Clean(n))
	at := (was - base) / by
	if near := math.Round(at); math.Abs(at-near) < 1e-9*max(1, math.Abs(at)) {
		at = near
	}
	if up {
		at = math.Floor(at) + 1
	} else {
		at = math.Ceil(at) - 1
	}
	if hasHi {
		at = min(at, math.Floor((hi-base)/by+1e-9))
	}
	if hasLo {
		at = max(at, 0)
	}
	to := base + at*by
	if up && to < was || !up && to > was || to == was && n.Get("value") != "" {
		return "", false
	}
	return plain(to), true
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
