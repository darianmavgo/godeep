package v8

import (
	"context"
	"runtime"
	"testing"
	"time"
	"weak"
)

// A page that registered one of its own globals with a FinalizationRegistry
// must still be freed when it is closed.
func TestFinalizationRegistryFreesIsolate(t *testing.T) {
	gone := func(src string) bool {
		w := func() weak.Pointer[Isolate] {
			iso := NewIsolate(TierConfig{})
			if _, err := iso.Eval(context.Background(), src); err != nil {
				t.Fatal(err)
			}
			return weak.Make(iso)
		}()
		for range 20 {
			runtime.GC()
			if w.Value() == nil {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}
	if !gone(`globalThis.keep = {}`) {
		t.Error("isolate without a registry is kept")
	}
	if !gone(`globalThis.keep = {}; globalThis.r = new FinalizationRegistry(function(){}); r.register(keep, 1)`) {
		t.Error("isolate with a registry is kept")
	}
}
