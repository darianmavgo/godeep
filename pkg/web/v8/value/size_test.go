package value

import (
	"reflect"
	"testing"
)

// A large page holds millions of these, so a new field needs a good reason.
func TestSizes(t *testing.T) {
	for _, x := range []struct {
		v   any
		max uintptr
	}{{Value{}, 48}, {Object{}, 96}, {Function{}, 144}, {Env{}, 64}} {
		if n := reflect.TypeOf(x.v).Size(); n > x.max {
			t.Errorf("%T takes %d bytes, more than %d", x.v, n, x.max)
		}
	}
}
