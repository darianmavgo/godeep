package js

import (
	"math"
	"runtime"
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
//	__webapi("medias", q)            the queries of a list, serialized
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
		case "medias":
			out := []any{}
			if len(a) > 1 {
				for _, q := range css.MediaQueries(toStr(a[1])) {
					out = append(out, q)
				}
			}
			return out, nil
		case "media":
			var q string
			var vw, vh float64
			if len(a) > 1 {
				q = toStr(a[1])
			}
			if len(a) > 3 {
				vw, vh = toFloat(a[2]), toFloat(a[3])
			}
			matches, s := css.Screen{W: vw, H: vh}.Media(q)
			return []any{matches, s}, nil
		}
		return nil, nil
	})
}
