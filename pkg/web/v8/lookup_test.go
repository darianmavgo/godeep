package v8

import (
	"context"
	"testing"
)

// Properties found through the lookup cache have to follow every change to the
// prototypes. Each case reads o.p, changes something and reads it again.
func TestLookupCacheFollowsPrototypes(t *testing.T) {
	for _, c := range []struct{ change, want string }{
		{"A.p = 2", "2"},
		{"delete A.p", "undefined"},
		{"B.p = 3", "3"},
		{"C.p = 4", "4"},
		{"Object.defineProperty(A, 'p', {get() { return 5 }})", "5"},
		{"Object.setPrototypeOf(B, {p: 6})", "6"},
		{"Object.setPrototypeOf(o, {p: 7})", "7"},
		{"Object.setPrototypeOf(C, new Proxy({}, {get: () => 8}))", "8"},
		{"o.p = 9", "9"},
		{"Object.freeze(A); A.p = 10", "1"},
	} {
		src := `(() => {
const A = {p: 1}, B = Object.create(A), C = Object.create(B), o = Object.create(C);
const get = (x, k) => x[k], named = (x) => x.p;
for (let i = 0; i < 40; i++) named({["k" + i]: 1, p: 0}); // more shapes than an inline cache holds
const before = [get(o, "p"), named(o), "p" in o].join();
` + c.change + `;
return before + " " + get(o, "p") + " " + named(o) + " " + ("p" in o) + " " + get(Object.create(C), "p");
})()`
		in := "true"
		if c.want == "undefined" || c.want == "8" {
			in = "false"
		}
		other := c.want
		switch c.change {
		case "Object.setPrototypeOf(o, {p: 7})", "o.p = 9":
			other = "1"
		}
		want := "1,1,true " + c.want + " " + c.want + " " + in + " " + other
		got, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), src)
		if err != nil || got.Str() != want {
			t.Errorf("%s: got %q (%v), want %q", c.change, got.Str(), err, want)
		}
	}
}
