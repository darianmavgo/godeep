package js

import "testing"

// Functions say how many arguments they need, as Chromium's interface files do,
// however the prelude writes them.
func TestFunctionLengths(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	got := evalString(t, rt, `[setTimeout, fetch, structuredClone, DOMMatrix.prototype.translateSelf, URL, Event].map((f) => f.length).join()`)
	if got != "1,1,1,0,1,1" {
		t.Error(got)
	}
}
