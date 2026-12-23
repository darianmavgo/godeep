package v8

import (
	"context"
	"testing"
	"time"
)

// A script in machine code still stops when it is told to.
func TestNativeLoopStops(t *testing.T) {
	iso := NewIsolate(tierConfigs["native"])
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := iso.Eval(ctx, `function f(n) { let s = 0; for (let i = 0; i < n; i++) s = (s + 3) % 1000; return s } for (let i = 0; i < 20; i++) f(9); f(1e13)`)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("stopped after %v with %v", time.Since(start), err)
	}
}
