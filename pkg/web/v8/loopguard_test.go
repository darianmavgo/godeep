package v8

import (
	"context"
	"testing"
)

// A loop that only uses a value as a number after it has looked at its type
// must not lose its optimized code to calls with something else.
func TestLoopGuardMixedTypes(t *testing.T) {
	iso := NewIsolate(tierConfigs["turboshaft"])
	v, err := iso.Eval(context.Background(), `
function f(x, n) { let s = 0; for (let i = 0; i < n; i++) { if (typeof x === 'number') { s += x; x = x + 1 } else s += 1 } return s }
let t = 0;
for (let i = 0; i < 100; i++) t += f(3, 20);
for (let i = 0; i < 400; i++) t += f(i % 2 ? 3 : {}, 20);
t`)
	if err != nil || v.ToString() != "79000" {
		t.Fatal(v.ToString(), err)
	}
	f, err := iso.Eval(context.Background(), "f")
	if err != nil {
		t.Fatal(err)
	}
	fn := f.Fn()
	t.Log("deopts", fn.Feedback.DeoptCount, "tier", fn.CurrentTier, fn.Feedback.DeoptReason)
	if fn.Feedback.DeoptCount > 2 {
		t.Errorf("gave up on optimized code %d times", fn.Feedback.DeoptCount)
	}
}
