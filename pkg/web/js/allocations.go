package js

import "godeep/pkg/web/v8"

// Sampled has a look at the scripts of r, which may be nil, from now on.
func Sampled(a *v8.Allocations, r *Runtime) {
	if r == nil {
		a.On(nil)
	} else {
		a.On(r.v8iso)
	}
}
