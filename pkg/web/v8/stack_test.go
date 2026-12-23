package v8

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/v8/value"
)

func TestStackSizeLimitsParser(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	iso.SetStackKB(100)
	heavy := "(function f(){return f}" + strings.Repeat("()", 800) + ")"
	src := "(class C { [(0 && (" + heavy + "), (function target(){ return 'k'; })())] = 1; })"
	_, err := iso.Eval(context.Background(), src)
	if err == nil || !strings.Contains(err.Error(), "Maximum call stack size exceeded") {
		t.Fatalf("direct: %v parseDepth=%d", err, iso.parseDepth)
	}
	iso = NewIsolate(DefaultTierConfig())
	iso.SetStackKB(100)
	_, err = iso.Eval(context.Background(), "eval(`"+src+"`)")
	if err == nil || !strings.Contains(err.Error(), "Maximum call stack size exceeded") {
		t.Fatalf("eval: %v parseDepth=%d", err, iso.parseDepth)
	}

	iso = NewIsolate(DefaultTierConfig())
	iso.SetStackKB(100)
	call := "f(" + strings.Repeat("0,", 15999) + "0)"
	_, err = iso.Eval(context.Background(), call)
	if err == nil || !strings.Contains(err.Error(), "Maximum call stack size exceeded") {
		t.Fatalf("wide call: %v slots=%d", err, iso.stackSlots)
	}

	iso = NewIsolate(DefaultTierConfig())
	iso.SetStackKB(100)
	iso.ModuleHost = sources{
		"cycle-root.mjs":   "export * from \"cycle-member.mjs\";\n" + call + ";\n",
		"cycle-member.mjs": "export * from \"cycle-root.mjs\";\n",
	}
	p, err := iso.EvalModule(context.Background(), "import \"cycle-root.mjs\";\n", "m:entry.mjs")
	if err != nil {
		if !strings.Contains(err.Error(), "Maximum call stack size exceeded") {
			t.Fatalf("import module: %v", err)
		}
	} else {
		if err := iso.DrainMicrotasks(context.Background()); err != nil {
			t.Fatalf("drain: %v", err)
		}
		st, reason := PromiseResult(p)
		if st != value.PromiseRejected || !strings.Contains(reason.ToString(), "Maximum call stack size exceeded") {
			t.Fatalf("cycle import: state %v reason %s", st, reason.ToString())
		}
	}

	iso = NewIsolate(DefaultTierConfig())
	iso.SetStackKB(100)
	iso.ModuleHost = sources{
		"cycle-root.mjs":   "export * from \"cycle-member.mjs\";\n" + call + ";\n",
		"cycle-member.mjs": "export * from \"cycle-root.mjs\";\n",
	}
	p, err = iso.EvalModule(context.Background(), "import \"cycle-root.mjs\";\n", "m:entry2.mjs")
	if err == nil {
		if err := iso.DrainMicrotasks(context.Background()); err != nil {
			t.Fatalf("drain: %v", err)
		}
	}
	p, err = iso.EvalModule(context.Background(), "import {missing} from \"cycle-member.mjs\";\n", "m:named.mjs")
	if err != nil {
		if !strings.Contains(err.Error(), "Maximum call stack size exceeded") {
			t.Fatalf("named import: %v", err)
		}
		return
	}
	if err := iso.DrainMicrotasks(context.Background()); err != nil {
		t.Fatalf("drain named: %v", err)
	}
	st, reason := PromiseResult(p)
	if st != value.PromiseRejected || !strings.Contains(reason.ToString(), "Maximum call stack size exceeded") {
		t.Fatalf("later import: state %v reason %s", st, reason.ToString())
	}
}
