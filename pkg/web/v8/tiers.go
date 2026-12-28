package v8

import (
	"context"
	"fmt"
	"strings"

	"godeep/pkg/web/v8/codegen"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/native"
	"godeep/pkg/web/v8/sparkplug"
	"godeep/pkg/web/v8/turboshaft"
	"godeep/pkg/web/v8/value"
)

// TierConfig controls invocation and loop-tick thresholds for tier-up.
type TierConfig struct {
	SparkplugThreshold  int
	MaglevThreshold     int
	TurboshaftThreshold int
	OSRLoopThreshold    int
	MaxDeoptsBeforePin  int
	NativeThreshold     int  // times around a loop on numbers before it gets machine code; 0: never
	WasmUnchecked       bool // WebAssembly can't be ended, and runs as wazero has it
	WasmInterpreted     bool // WebAssembly has no machine code, as where wazero can't make any: on GoDeep

	cover *Coverage // set while the developer tools count calls, and nothing is optimized
}

// DefaultTierConfig returns the thresholds for pages: Ignition -> Sparkplug ->
// Turboshaft. A function that is called often is optimized once: with Maglev in
// between, at 32 calls, compiling twice cost real pages more time than the
// earlier code saved.
func DefaultTierConfig() TierConfig {
	return TierConfig{
		SparkplugThreshold:  8,
		MaglevThreshold:     128,
		TurboshaftThreshold: 128,
		OSRLoopThreshold:    256,
		MaxDeoptsBeforePin:  3,
		NativeThreshold:     native.Hot,
	}
}

// callJS runs a function in the tier it has earned: Ignition -> Sparkplug ->
// Maglev -> Turboshaft, by the number of calls and loop iterations.
func (iso *Isolate) callJS(ctx context.Context, fn *value.Function, this V, args []V, newTarget V) (V, error) {
	if ba := fn.Bytecode.(*ignition.BytecodeArray); ba.Guarded {
		if k := iso.checks; k != nil && !k.host && newTarget.Kind() != value.KindUndefined {
			return V{}, k.refuse() // before its arguments are looked at
		}
		if s := iso.signature(fn, this); s != nil {
			return iso.callGuarded(ctx, s, fn, this, args, newTarget)
		}
	}
	return iso.runJS(ctx, fn, this, args, newTarget)
}

func (iso *Isolate) runJS(ctx context.Context, fn *value.Function, this V, args []V, newTarget V) (V, error) {
	if iso.checks != nil {
		return iso.checks.run(ctx, fn, this, args, newTarget)
	}
	ba := ignition.Prepare(fn)
	fb := fn.Feedback
	fb.InvocationCount++
	if score := fb.InvocationCount + fb.LoopTicks/16; score >= iso.cfg.SparkplugThreshold {
		iso.baseline(ba)
		tier := value.TierSparkplug
		if score >= iso.cfg.MaglevThreshold && fb.DeoptCount < iso.cfg.MaxDeoptsBeforePin && maglev.CanCompile(ba) && !(ba.Debugger && iso.dbg != nil) {
			tier = iso.optimize(ba, fb, score)
		}
		fn.CurrentTier = tier
		var g *maglev.Graph
		switch tier {
		case value.TierMaglev:
			g = ba.Maglev.(*maglev.Code).Graph
		case value.TierTurboshaft:
			g = &ba.Turboshaft.(*turboshaft.Code).Graph.Graph
		}
		if g != nil {
			info := iso.newInfo()
			info.Fn, info.This, info.Ctor = fn, this, newTarget.Kind() != value.KindUndefined
			info.NewTarget = newTarget
			v, err := maglev.Exec(ctx, iso, info, g, args)
			iso.freeCallInfo(info)
			return v, err
		}
	}
	return ignition.RunWithTarget(ctx, iso, fn, this, args, newTarget)
}

func (iso *Isolate) baseline(ba *ignition.BytecodeArray) {
	if ba.Fast == nil {
		c := sparkplug.Compile(ba)
		c.Install()
		ba.Sparkplug = c
	}
}

// maxCompiles is how often one function may be optimized. Few need it more than
// twice, and each time costs time and memory.
const maxCompiles = 40

// optimize compiles ba for the tier that score asks for and returns the tier
// that it has code for.
func (iso *Isolate) optimize(ba *ignition.BytecodeArray, fb *value.FeedbackVector, score int) value.Tier {
	if ba.Turboshaft != nil {
		return value.TierTurboshaft
	}
	if ba.Maglev == nil {
		if ba.Compiles++; ba.Compiles > maxCompiles {
			ba.NoOpt = true
			return value.TierSparkplug
		}
	}
	if score >= iso.cfg.TurboshaftThreshold {
		if c, err := turboshaft.Compile(ba, fb); err == nil {
			ba.Turboshaft, ba.Maglev, ba.Top = c, nil, &c.Graph.Graph
			c.Graph.Native = iso.nativeLoops()
			return value.TierTurboshaft
		}
		ba.NoOpt = true
		return value.TierSparkplug
	}
	if ba.Maglev == nil {
		c, err := maglev.Compile(ba, fb)
		if err != nil {
			ba.NoOpt = true
			return value.TierSparkplug
		}
		c.Graph.Native = iso.nativeLoops()
		ba.Maglev = c
	}
	return value.TierMaglev
}

// nativeLoops returns what compiles loops to machine code, or nil if that is
// off or the machine has none.
func (iso *Isolate) nativeLoops() maglev.Native {
	if iso.cfg.NativeThreshold > 0 && iso.native == nil {
		if iso.native = native.New(context.Background(), iso.cfg.NativeThreshold); iso.native == nil {
			iso.cfg.NativeThreshold = 0
		}
	}
	if iso.native == nil {
		return nil // not a nil Engine in an interface
	}
	return iso.native
}

// SetNativeLoops turns the machine code of number loops on or off, for the
// functions that are optimized from then on.
func (iso *Isolate) SetNativeLoops(on bool) {
	if iso.cfg.NativeThreshold, iso.native = 0, nil; on {
		iso.cfg.NativeThreshold = native.Hot
	}
}

// OnLoopBackEdge implements OSR (On-Stack Replacement): a loop that becomes
// hot without returning from its function goes on in Sparkplug code, and then,
// if this returns true, in Turboshaft code (RunLoop).
func (iso *Isolate) OnLoopBackEdge(fn *value.Function) bool {
	if iso.checks != nil {
		return false
	}
	fb := fn.Feedback
	if fn.CurrentTier == value.TierIgnition && fb.LoopTicks >= iso.cfg.OSRLoopThreshold {
		iso.baseline(fn.Bytecode.(*ignition.BytecodeArray))
		fn.CurrentTier = value.TierSparkplug
		iso.OSRCount++
	}
	return fb.LoopTicks/16 >= iso.cfg.TurboshaftThreshold && fb.DeoptCount < iso.cfg.MaxDeoptsBeforePin &&
		maglev.CanCompileLoops(fn.Bytecode.(*ignition.BytecodeArray))
}

// RunLoop goes on in Turboshaft code that starts at the loop that st is at.
func (iso *Isolate) RunLoop(ctx context.Context, info *ignition.CallInfo, st *ignition.FrameState) (V, bool, error) {
	ba := info.Fn.Bytecode.(*ignition.BytecodeArray)
	code, ok := ba.Loops[st.PC]
	if ba.Compiles >= maxCompiles && !ok {
		return V{}, false, nil
	}
	if !ok {
		ba.Compiles++
		if ba.Loops == nil {
			ba.Loops = map[int]any{}
		}
		c, err := turboshaft.CompileAt(ba, info.Fn.Feedback, &maglev.Entry{PC: st.PC, Tries: len(st.Handlers)})
		if err == nil {
			c.Graph.Native = iso.nativeLoops()
			code = &c.Graph.Graph
		}
		ba.Loops[st.PC] = code
	}
	if code == nil {
		return V{}, false, nil
	}
	iso.LoopEntries++
	v, err := maglev.ExecAt(ctx, iso, info, code.(*maglev.Graph))
	return v, err != ignition.Moved, err
}

// EmitMachineCode lowers a function to native ARM64 or AMD64 machine code
// bytes and disassembly.
func (iso *Isolate) EmitMachineCode(fn *value.Function, arch string) (*codegen.MachineCode, error) {
	if fn == nil || fn.Bytecode == nil {
		return nil, fmt.Errorf("v8: function has no bytecode")
	}
	ba := ignition.Prepare(fn)
	ts, ok := ba.Turboshaft.(*turboshaft.Code)
	if !ok {
		var err error
		if ts, err = turboshaft.Compile(ba, fn.Feedback); err != nil {
			return nil, err
		}
	}
	switch strings.ToLower(arch) {
	case "arm64", "aarch64":
		return codegen.LowerTurboshaftARM64(ts.Graph), nil
	case "amd64", "x86_64", "x64":
		return codegen.LowerTurboshaftAMD64(ts.Graph), nil
	}
	return nil, fmt.Errorf("v8: unsupported arch %q", arch)
}

// NativeCount returns how many loops have machine code.
func (iso *Isolate) NativeCount() int {
	if iso.native == nil {
		return 0
	}
	return iso.native.Compiled
}
