package aop

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"math"
	"time"

	"godeep/kernel/fdt"
)

// Calibration and reports of the light and motion sensors, after Aurora's
// Linux (drivers/iio/common/aop_sensors/aop_motion.rs and aop_als.rs). The
// accelerometer and gyroscope send nothing until they have the machine's
// factory calibration, which the boot loader copies from Apple's device
// tree (pkg/goboot/kboot setMotionCal).

const (
	propALSCal       = 0xb
	propRangeIntr    = 75
	propNominalExtr  = 76
	propRangeExtr    = 77
	statusKept       = 0xe000_02c7 // a calibration set earlier stays
	alsInterval      = 200000      // µs
	motionInterval   = 20000       // µs
	motionReportLen  = 22
	accelScale       = 149638e-9 // m/s² per unit
	gyroScale        = 266e-9    // rad/s per unit
	standardGravity  = 9.80665
	sensorsFirstWait = 3 * time.Second
)

// fw/ holds als-cal.bin when make native found it, and otherwise a README.
//
//go:embed fw
var fwFS embed.FS

// setting is one property to write to a sensor.
type setting struct {
	tag   uint32
	value []byte
}

// motionCal reads the calibration from an apple,aop-accel or -gyro node.
func motionCal(n *fdt.Node) ([]setting, error) {
	var out []setting
	for _, p := range []struct {
		tag  uint32
		name string
	}{
		{propRangeIntr, "apple,range-intrinsic-cal"},
		{propNominalExtr, "apple,nominal-extrinsic-cal"},
		{propRangeExtr, "apple,range-extrinsic-cal"},
	} {
		v, ok := n.Props[p.name]
		if !ok {
			return nil, fmt.Errorf("no %s from the boot loader", p.name)
		}
		c, err := location0(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.name, err)
		}
		out = append(out, setting{p.tag, c})
	}
	return out, nil
}

// location0 finds the packet for location 0: a header (byte 2 the number of
// packets, byte 3 the format, 1), then per packet its location, length and
// bytes.
func location0(b []byte) ([]byte, error) {
	if len(b) < 4 || b[3] != 1 {
		return nil, errors.New("unknown calibration format")
	}
	count, b := b[2], b[4:]
	for range count {
		if len(b) < 8 {
			break
		}
		loc, n := le.Uint32(b), uint64(le.Uint32(b[4:]))
		b = b[8:]
		if n > uint64(len(b)) {
			break
		}
		if loc == 0 {
			return b[:n], nil
		}
		b = b[n:]
	}
	return nil, errors.New("no calibration for location 0")
}

// vector decodes an accel or gyro report: three signed words from byte 6.
func vector(d []byte, scale float64) ([3]float64, bool) {
	var v [3]float64
	if len(d) != motionReportLen {
		return v, false
	}
	for i := range v {
		v[i] = float64(int32(le.Uint32(d[6+4*i:]))) * scale
	}
	return v, true
}

func length(v [3]float64) float64 { return math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2]) }

func (a *AOP) vector(name string, scale float64) ([3]float64, bool) {
	r, ok := a.Last(name)
	if !ok {
		return [3]float64{}, false
	}
	return vector(r.Data, scale)
}

// Acceleration is the accelerometer's newest value in m/s².
func (a *AOP) Acceleration() ([3]float64, bool) { return a.vector("accel", accelScale) }

// Rotation is the gyroscope's newest value in rad/s.
func (a *AOP) Rotation() ([3]float64, bool) { return a.vector("gyro", gyroScale) }

// sensors calibrates the sensors that need asking and turns on their
// reports. The lid angle comes by itself.
func (a *AOP) sensors(ctx context.Context, c Config) {
	als, err := fwFS.ReadFile("fw/als-cal.bin")
	if err != nil || len(als) == 0 {
		a.note("als: no calibration in this image")
	}
	for _, x := range []struct {
		name string
		us   uint32
		cal  []setting
		err  error
	}{
		{"als", alsInterval, []setting{{propALSCal, als}}, nil},
		{"accel", motionInterval, c.Accel, c.AccelErr},
		{"gyro", motionInterval, c.Gyro, c.GyroErr},
	} {
		if x.err != nil {
			a.note("%s: left off: %v", x.name, x.err)
			continue
		}
		fctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		s, err := a.Find(fctx, x.name)
		cancel()
		if err != nil {
			a.note("%v", err)
			continue
		}
		if code, b, err := a.GetProperty(ctx, s, propName); err != nil {
			a.note("%s: %v", x.name, err)
		} else {
			a.note("%s: chip %q (code %#x)", x.name, cstring(b), code)
		}
		for _, p := range x.cal {
			if len(p.value) == 0 {
				continue
			}
			if code, err := a.SetProperty(ctx, s, p.tag, p.value); err != nil || code != 0 && code != statusKept {
				a.note("%s: calibration %d (%d bytes): code %#x, %v", x.name, p.tag, len(p.value), code, err)
			}
		}
		code, err := a.SetProperty(ctx, s, propInterval, le.AppendUint32(nil, x.us))
		a.note("%s: a report every %d µs: code %#x, %v", x.name, x.us, code, err)
	}
}

// checkSensors says what is wrong with the light and motion sensors' live
// values: the Mac lies still, so it feels gravity and hardly turns.
func (a *AOP) checkSensors() error {
	var errs []error
	if _, ok := a.Lux(); !ok {
		errs = append(errs, errors.New("no light report"))
	}
	if v, ok := a.Acceleration(); !ok {
		errs = append(errs, errors.New("no accelerometer report"))
	} else if g := length(v); math.Abs(g-standardGravity) > 1 {
		errs = append(errs, fmt.Errorf("gravity is %.2f m/s²", g))
	}
	if v, ok := a.Rotation(); !ok {
		errs = append(errs, errors.New("no gyroscope report"))
	} else if r := length(v); r > 0.5 {
		errs = append(errs, fmt.Errorf("the gyroscope turns at %.2f rad/s", r))
	}
	return errors.Join(errs...)
}
