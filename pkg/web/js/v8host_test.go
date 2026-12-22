package js

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

func TestRuntimeV8IntegrationAndCleanWindowSurface(t *testing.T) {
	var logs []string
	rt, err := New(Options{
		Virtual: true,
		Console: func(level, msg string) {
			logs = append(logs, level+":"+msg)
		},
	})
	if err != nil {
		t.Fatalf("js.New: %v", err)
	}
	defer rt.Close()
	doc, err := dom.ParseString(`<!doctype html><html><body></body></html>`)
	if err != nil {
		t.Fatalf("dom.ParseString: %v", err)
	}
	BindDOM(rt, doc, nil)
	if err := rt.RunPrelude(); err != nil {
		t.Fatalf("RunPrelude: %v", err)
	}

	// Verify __v8 is stripped from globalThis after RunPrelude (zero WebIDL leak).
	leaked, err := rt.EvalAny(`Object.getOwnPropertyNames(globalThis).includes("__v8")`)
	if err != nil {
		t.Fatalf("check __v8 leak: %v", err)
	}
	if leaked != false {
		t.Fatalf("__v8 leaked onto globalThis")
	}

	// Mirror a page script function into V8 and drive it from Ignition -> Turboshaft.
	n := rt.TryMirrorV8(`
		function hotSum(n) {
			let s = 0;
			let i = 0;
			while (i < n) {
				s = s + i;
				i = i + 1;
			}
			return s;
		}
	`)
	if n != 1 {
		t.Fatalf("TryMirrorV8 = %d, want 1", n)
	}

	ctx := context.Background()
	for i := 0; i < 140; i++ {
		res, err := rt.CallV8(ctx, "hotSum", value.Smi(20))
		if err != nil {
			t.Fatalf("CallV8 iter %d: %v", i, err)
		}
		if res.ToNumber() != 190 {
			t.Fatalf("CallV8 iter %d = %v, want 190", i, res.ToNumber())
		}
	}

	stats := rt.V8Stats()
	if len(stats.Funcs) != 1 {
		t.Fatalf("expected 1 V8 function, got %d", len(stats.Funcs))
	}
	f := stats.Funcs[0]
	if f.Tier != value.TierTurboshaft {
		t.Fatalf("hotSum tier = %s, want Turboshaft", f.Tier)
	}
	if f.ARM64Bytes == 0 || f.AMD64Bytes == 0 {
		t.Fatalf("expected native codegen bytes > 0, got arm64=%d amd64=%d", f.ARM64Bytes, f.AMD64Bytes)
	}
	if !strings.Contains(stats.Format(), "tier=Turboshaft") {
		t.Fatalf("unexpected V8Stats format: %s", stats.Format())
	}

	// Verify EvalV8 forwards console.log to Runtime.console.
	if _, err := rt.EvalV8(ctx, `console.log("v8-integrated", 42)`); err != nil {
		t.Fatalf("EvalV8: %v", err)
	}
	found := false
	for _, l := range logs {
		if l == "log:v8-integrated 42" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected console.log forwarded, got %v", logs)
	}
}
