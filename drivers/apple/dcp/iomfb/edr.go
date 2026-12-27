package iomfb

// EDR headroom and ProMotion/VRR refresh policy after Aurora Silicon's
// dcp-edr.h and dcp-refresh.h (MIT-licensed, Copyright 2026 Ryan Murray).

const (
	// EDRUnity is SDR white at the panel level (x1000).
	EDRUnity  uint32 = 1000
	EDRStepUp uint32 = 1047 // x1000 per swap

	// Firmware 27 panel ramp rate in Q32 per microsecond:
	// (e^(1.2951 / 1e6) - 1) * 2^32.
	EDRRampRateQ32 uint64 = 5563
	EDRTickUs      uint32 = 8333
	EDRHoldoffUs   uint32 = 50000
)

// EDRCeiling converts the ADT backlight EDRPotentialHeadroom (16.16 fixed
// point) to a ceiling x1000. Returns 0 when the panel has no EDR headroom.
func EDRCeiling(fixedQ16 uint32) uint32 {
	hm := (uint64(fixedQ16) * uint64(EDRUnity)) >> 16
	if hm > uint64(EDRUnity) && hm <= 0xffff_ffff {
		return uint32(hm)
	}
	return 0
}

// EDRTarget returns the headroom x1000 for peak / sdr, clamped to [1000, ceiling]
// when ceiling is non-zero.
func EDRTarget(peak, sdr, ceiling uint32) uint32 {
	target := EDRUnity
	if sdr > 0 && peak > sdr {
		target = uint32((uint64(peak) * uint64(EDRUnity)) / uint64(sdr))
	}
	if ceiling > 0 {
		if target < EDRUnity {
			target = EDRUnity
		} else if target > ceiling {
			target = ceiling
		}
	}
	return target
}

// EDRNext computes the headroom for the next swap: up one step per swap,
// down immediately. When SDR white drops while ramping up, headroom holds the
// panel level up to target.
func EDRNext(cur, target, prevSDR, sdr uint32) uint32 {
	if target < cur {
		return target
	}
	if target == cur {
		return cur
	}
	if sdr > 0 && prevSDR > sdr {
		held := (uint64(cur)*uint64(prevSDR) + uint64(sdr)/2) / uint64(sdr)
		if held < uint64(target) {
			return uint32(held)
		}
		return target
	}
	step := (uint64(cur)*uint64(EDRStepUp))/uint64(EDRUnity) + 1
	if step < uint64(target) {
		return uint32(step)
	}
	return target
}

// EDRRampFactor computes e^(rate * us) in 32.32 fixed point using a 3rd-order
// Taylor expansion, clamping us to 100 ms.
func EDRRampFactor(us uint32) uint64 {
	if us > 100_000 {
		us = 100_000
	}
	x := EDRRampRateQ32 * uint64(us)
	x2 := mulU64Shr32(x, x)
	x3 := mulU64Shr32(x2, x)
	return (uint64(1) << 32) + x + x2/2 + x3/6
}

// EDRNextTimed computes the headroom us microseconds after the previous swap.
func EDRNextTimed(cur, target, capVal, prevSDR, sdr, us uint32) uint32 {
	if cur > capVal {
		return capVal
	}
	f := EDRRampFactor(us)
	if target > cur && sdr > 0 && prevSDR > sdr {
		held := (uint64(cur)*uint64(prevSDR) + uint64(sdr)/2) / uint64(sdr)
		if held < uint64(target) {
			return uint32(held)
		}
		return target
	}
	if target > cur {
		next := mulU64Shr32(uint64(cur), f)
		if next < uint64(cur)+1 {
			next = uint64(cur) + 1
		}
		if next > uint64(target) {
			return target
		}
		return uint32(next)
	}
	if target < cur {
		// Divide cur by f (in Q32): cur * 2^32 / f.
		next := (uint64(cur) << 32) / f
		if cur > 0 && next > uint64(cur)-1 {
			next = uint64(cur) - 1
		}
		if next < uint64(target) {
			return target
		}
		return uint32(next)
	}
	return cur
}

func mulU64Shr32(a, b uint64) uint64 {
	// Split into 32-bit limbs to avoid uint64 overflow without math/bits.
	aHi, aLo := a>>32, a&0xffff_ffff
	bHi, bLo := b>>32, b&0xffff_ffff
	p0 := aLo * bLo
	p1 := aLo * bHi
	p2 := aHi * bLo
	p3 := aHi * bHi
	mid := (p0 >> 32) + (p1 & 0xffff_ffff) + (p2 & 0xffff_ffff)
	return (p3 << 32) + (p1 >> 32) + (p2 >> 32) + mid
}

// IsProMotionRate reports whether rateQ16 (16.16 Hz) is nominal 120 Hz or
// 120*1000/1001 Hz (within ±0.2%).
func IsProMotionRate(rateQ16 uint32) bool {
	nom := uint32(120 << 16)
	tol := nom / 500
	return rateQ16 >= nom-tol && rateQ16 <= nom+tol
}

// RefreshRange returns the adaptive-sync [low, high] rate range (16.16 Hz)
// for a display mode. Internal ProMotion 120 Hz panels without explicit
// bounds default to [24 Hz, rate].
func RefreshRange(rateQ16, minQ16, maxQ16 uint32, internal bool) (low, high uint32, ok bool) {
	if minQ16 == 0 && maxQ16 == 0 && internal && IsProMotionRate(rateQ16) {
		minQ16 = 24 << 16
		maxQ16 = rateQ16
	}
	if minQ16 < (1<<16) || minQ16 >= maxQ16 || maxQ16 > rateQ16 || maxQ16 > (65535<<16) {
		return 0, 0, false
	}
	return minQ16, maxQ16, true
}

// NeedsDeadline reports whether swaps in this mode should carry a presentation
// deadline (120 Hz timestamps hint).
func NeedsDeadline(rateQ16 uint32, vrr, internal, everyInternal bool) bool {
	return vrr || (internal && (everyInternal || IsProMotionRate(rateQ16)))
}

// VRRFloor tracks the adaptive sync minimum rate (16.16 Hz) sent live via
// set_parameter_dcp(ParamAdaptiveSync, ...).
type VRRFloor struct {
	On   uint32
	Off  uint32
	Sent uint32
}

// Arm records a mode's VRR bounds after a mode set.
func (f *VRRFloor) Arm(minQ16, maxQ16, nominalQ16 uint32) {
	f.On = minQ16
	if maxQ16 > 0 && maxQ16 < nominalQ16 {
		f.Off = maxQ16
	} else {
		f.Off = nominalQ16
	}
	f.Sent = minQ16
}

// Target returns the minimum refresh rate word to send for the desired state.
func (f VRRFloor) Target(vrrEnabled bool) uint32 {
	if vrrEnabled {
		return f.On
	}
	return f.Off
}

// AdaptiveSyncReq encodes set_parameter_dcp for ParamAdaptiveSync with a
// single 16.16 Hz minimum refresh rate value.
func AdaptiveSyncReq(minRateQ16 uint32) []byte {
	b := ParameterReq(ParamAdaptiveSync, 1)
	le.PutUint32(b[4:], minRateQ16)
	return b
}
