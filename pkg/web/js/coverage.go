package js

import "godeep/pkg/web/v8"

// Cover has the calls of functions counted, or no longer.
func (r *Runtime) Cover(on bool) { r.v8iso.Cover(on) }

// Covering reports whether they are.
func (r *Runtime) Covering() bool { return r.v8iso.Covering() }

// TakeCovered is v8.Isolate's.
func (r *Runtime) TakeCovered(counts bool) []v8.Covered { return r.v8iso.TakeCovered(counts) }

// EndNatives is v8.Isolate's: what is global from now on is the page's.
func (r *Runtime) EndNatives() { r.v8iso.EndNatives() }
