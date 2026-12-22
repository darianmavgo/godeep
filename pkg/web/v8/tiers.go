package v8

import (
	"context"
	"fmt"
	"strings"

	"godeep/pkg/web/v8/codegen"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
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
}

// DefaultTierConfig returns V8-style tier-up thresholds tuned for responsive
// promotion across Ignition -> Sparkplug -> Maglev -> Turboshaft.
func DefaultTierConfig() TierConfig {
	return TierConfig{
		SparkplugThreshold:  8,
		MaglevThreshold:     32,
		TurboshaftThreshold: 128,
		OSRLoopThreshold:    256,
		MaxDeoptsBeforePin:  3,
	}
}

// callJS runs a function in the tier it has earned: Ignition -> Sparkplug ->
// Maglev -> Turboshaft, by the number of calls and loop iterations.
func (iso *Isolate) callJS(ctx context.Context, fn *value.Function, this V, args []V, newTarget V) (V, error) {
	ba := ignition.Prepare(fn)
	fb := fn.Feedback
	fb.InvocationCount++
	if score := fb.InvocationCount + fb.LoopTicks/16; score >= iso.cfg.SparkplugThreshold {
		iso.baseline(ba)
		tier := value.TierSparkplug
		if score >= iso.cfg.MaglevThreshold && fb.DeoptCount < iso.cfg.MaxDeoptsBeforePin && maglev.CanCompile(ba) {
			tier = iso.optimize(ba, fb, score)
		}
		fn.CurrentTier, fn.Sparkplug, fn.Maglev, fn.Turboshaft = tier, ba.Sparkplug, ba.Maglev, ba.Turboshaft
		var g *maglev.Graph
		switch tier {
		case value.TierMaglev:
			g = ba.Maglev.(*maglev.Code).Graph
		case value.TierTurboshaft:
			g = &ba.Turboshaft.(*turboshaft.Code).Graph.Graph
		}
		if g != nil {
			info := iso.newInfo()
			info.Fn, info.This, info.Ctor = fn, this, newTarget.Kind != value.KindUndefined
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

// optimize compiles ba for the tier that score asks for and returns the tier
// that it has code for.
func (iso *Isolate) optimize(ba *ignition.BytecodeArray, fb *value.FeedbackVector, score int) value.Tier {
	if ba.Turboshaft != nil {
		return value.TierTurboshaft
	}
	if score >= iso.cfg.TurboshaftThreshold {
		if c, err := turboshaft.Compile(ba, fb); err == nil {
			ba.Turboshaft = c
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
		ba.Maglev = c
	}
	return value.TierMaglev
}

// OnLoopBackEdge implements OSR (On-Stack Replacement): a loop that becomes
// hot without returning from its function goes on in Sparkplug code.
func (iso *Isolate) OnLoopBackEdge(ctx context.Context, fn *value.Function, this V, pc int, regs []V, acc V) (V, bool, error) {
	if fn.CurrentTier == value.TierIgnition && fn.Feedback.LoopTicks >= iso.cfg.OSRLoopThreshold {
		iso.baseline(fn.Bytecode.(*ignition.BytecodeArray))
		fn.CurrentTier = value.TierSparkplug
		iso.OSRCount++
	}
	return V{}, false, nil
}

// EmitMachineCode lowers a function to native ARM64 or AMD64 machine code
// bytes and disassembly.
func (iso *Isolate) EmitMachineCode(fn *value.Function, arch string) (*codegen.MachineCode, error) {
	if fn == nil || fn.Bytecode == nil {
		return nil, fmt.Errorf("v8: function has no bytecode")
	}
	ts, ok := fn.Turboshaft.(*turboshaft.Code)
	if !ok {
		ba := ignition.Prepare(fn)
		var err error
		if ts, err = turboshaft.Compile(ba, fn.Feedback); err != nil {
			return nil, err
		}
		fn.Turboshaft = ts
	}
	switch strings.ToLower(arch) {
	case "arm64", "aarch64":
		return codegen.LowerTurboshaftARM64(ts.Graph), nil
	case "amd64", "x86_64", "x64":
		return codegen.LowerTurboshaftAMD64(ts.Graph), nil
	}
	return nil, fmt.Errorf("v8: unsupported arch %q", arch)
}
