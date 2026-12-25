package nativecheck

import (
	"context"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/v8"
)

// The check of the machine passes with wazero's interpreter too, which GoDeep has.
func TestEndlessWasmInterpreted(t *testing.T) {
	on, off := v8.DefaultTierConfig(), v8.DefaultTierConfig()
	on.WasmInterpreted, off.WasmInterpreted, off.WasmUnchecked = true, true, true
	if err := endlessWith(t.Context(), t.Logf, off, on); err != nil {
		t.Error(err)
	}
}

// It gives up on a program that doesn't end, and says where it was.
func TestEndlessWasmGivesUp(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var out strings.Builder
	err := EndlessWasm(ctx, &out, func(func()) {})
	if err == nil || !strings.Contains(err.Error(), "given up") {
		t.Errorf("%v, %q", err, out.String())
	}
}
