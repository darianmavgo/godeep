package js

import (
	"math"
	"regexp"
	"runtime"
	"strings"
	"time"

	"godeep/pkg/web/css"
)

// initWebAPIHost registers the small Go helpers behind window.matchMedia,
// navigator.hardwareConcurrency, and Date.prototype.getTimezoneOffset:
//
//	__webapi("cpus")                 runtime.NumCPU() (HTML §8.9.1.7)
//	__webapi("tzOffset", ms)         minutes west of UTC from time.Local (with DST)
//	__webapi("media", q, vw, vh)     [matches, serialized media] for a
//	                                 MediaQueryList when the page host has
//	                                 no answer of its own (no dark mode known:
//	                                 light, as a browser with no preference)
func (r *Runtime) initWebAPIHost() {
	_ = r.Register("__webapi", func(a []any) (any, error) {
		op := ""
		if len(a) > 0 {
			op = toStr(a[0])
		}
		switch op {
		case "cpus":
			return runtime.NumCPU(), nil
		case "tzOffset":
			if len(a) < 2 {
				return nil, nil
			}
			ms := toFloat(a[1])
			if math.IsNaN(ms) || math.IsInf(ms, 0) {
				return nil, nil
			}
			_, offSec := time.UnixMilli(int64(ms)).In(time.Local).Zone()
			return -offSec / 60, nil
		case "media":
			var q string
			var vw, vh float64
			if len(a) > 1 {
				q = toStr(a[1])
			}
			if len(a) > 3 {
				vw, vh = toFloat(a[2]), toFloat(a[3])
			}
			s := serializeMedia(q)
			return []any{s != "not all" && css.EvalMediaFor(s, vw, vh, false), s}, nil
		}
		return nil, nil
	})
}

var (
	mediaSpaceRe = regexp.MustCompile(`\s+`)
	mediaColonRe = regexp.MustCompile(`\(\s*([a-z-]+)\s*:\s*`)
	mediaParenRe = regexp.MustCompile(`\(\s+|\s+\)`)
	mediaCommaRe = regexp.MustCompile(`\s*,\s*`)
)

// serializeMedia is a MediaQueryList's media text (CSSOM "serialize a
// media query list"): lowercase, single spaces, "(feature: value)", ", "
// between queries; unbalanced parentheses make the query "not all".
func serializeMedia(q string) string {
	s := strings.TrimSpace(mediaSpaceRe.ReplaceAllString(q, " "))
	if s == "" {
		return ""
	}
	depth := 0
	for _, ch := range s {
		switch ch {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return "not all"
			}
		}
	}
	if depth != 0 {
		return "not all"
	}
	s = strings.ToLower(s)
	s = mediaParenRe.ReplaceAllStringFunc(s, strings.TrimSpace)
	s = mediaColonRe.ReplaceAllString(s, "($1: ")
	s = mediaCommaRe.ReplaceAllString(s, ", ")
	return s
}
