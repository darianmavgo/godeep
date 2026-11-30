// Package tmp103 drives the Texas Instruments TMP103 I2C digital temperature
// sensor ("ti,tmp103" / "temperature,tmp103"), after Linux's hwmon/tmp103.c.
//
// Each sensor exposes 4 one-byte registers over I2C:
//   - 0x00 TEMP: signed 8-bit temperature in °C (-55..+127 °C, 1 °C resolution)
//   - 0x01 CONF: operating mode (shutdown/one-shot/continuous) and rate
//   - 0x02 TLOW: signed 8-bit low threshold in °C
//   - 0x03 THIGH: signed 8-bit high threshold in °C
package tmp103

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/dev"
)

// Compatible strings in Linux/Asahi and Apple Device Trees.
const (
	Compatible      = "ti,tmp103"
	CompatibleApple = "temperature,tmp103"
)

// Register addresses.
const (
	RegTemp  = 0x00
	RegConf  = 0x01
	RegTLow  = 0x02
	RegTHigh = 0x03

	ConfModeMask   = 0x03
	ConfShutdown   = 0x00
	ConfOneShot    = 0x01
	ConfContinuous = 0x02
)

// Bus is the slice of drivers/apple/i2c.Bus required by TMP103.
type Bus interface {
	ReadRaw(ctx context.Context, addr, reg byte, n int) ([]byte, error)
	Write(ctx context.Context, addr byte, data []byte) error
}

// Config identifies the parent I2C bus and 7-bit address of a TMP103.
type Config struct {
	Bus  string
	Addr byte
}

// Sensor is the published service for a TMP103 chip.
type Sensor struct {
	bus  Bus
	addr byte
}

// New creates a Sensor on bus at 7-bit I2C address addr.
func New(bus Bus, addr byte) *Sensor {
	return &Sensor{bus: bus, addr: addr}
}

// TempC reads the current temperature in degrees Celsius.
func (s *Sensor) TempC(ctx context.Context) (int, error) {
	b, err := s.bus.ReadRaw(ctx, s.addr, RegTemp, 1)
	if err != nil {
		return 0, err
	}
	if len(b) != 1 {
		return 0, errors.New("tmp103: short temperature read")
	}
	return int(int8(b[0])), nil
}

// Limits reads the low and high alert thresholds in degrees Celsius.
func (s *Sensor) Limits(ctx context.Context) (low, high int, err error) {
	lb, err := s.bus.ReadRaw(ctx, s.addr, RegTLow, 1)
	if err != nil {
		return 0, 0, err
	}
	hb, err := s.bus.ReadRaw(ctx, s.addr, RegTHigh, 1)
	if err != nil {
		return 0, 0, err
	}
	return int(int8(lb[0])), int(int8(hb[0])), nil
}

// SetLimits writes the low and high alert thresholds (clamped to int8 range).
func (s *Sensor) SetLimits(ctx context.Context, low, high int) error {
	if low < -55 || low > 127 || high < -55 || high > 127 || low > high {
		return fmt.Errorf("tmp103: invalid limits [%d, %d]", low, high)
	}
	if err := s.bus.Write(ctx, s.addr, []byte{RegTLow, byte(int8(low))}); err != nil {
		return err
	}
	return s.bus.Write(ctx, s.addr, []byte{RegTHigh, byte(int8(high))})
}

// Devices reports the live sensor reading for lsdev.
func (s *Sensor) Devices() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	t, err := s.TempC(ctx)
	if err != nil {
		return []string{fmt.Sprintf("TMP103 @%#02x: %v", s.addr, err)}
	}
	low, high, err := s.Limits(ctx)
	if err != nil {
		return []string{fmt.Sprintf("TMP103 @%#02x: %d°C", s.addr, t)}
	}
	return []string{fmt.Sprintf("TMP103 @%#02x: %d°C (limits %d..%d°C)", s.addr, t, low, high)}
}

// Drivers returns device drivers for both standard and Apple compatible strings.
func Drivers() []dev.Driver {
	return []dev.Driver{driverFor(Compatible), driverFor(CompatibleApple)}
}

func driverFor(compat string) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("tmp103: no configuration from the board")
		}
		v, err := d.Lookup(ctx, c.Bus)
		if err != nil {
			return err
		}
		bus, ok := v.(Bus)
		if !ok {
			return fmt.Errorf("tmp103: %s does not implement raw I2C", c.Bus)
		}
		s := New(bus, c.Addr)
		// Ensure continuous conversion mode (preserving upper rate/flag bits).
		if conf, err := bus.ReadRaw(ctx, c.Addr, RegConf, 1); err == nil && len(conf) == 1 {
			if conf[0]&ConfModeMask == ConfShutdown {
				_ = bus.Write(ctx, c.Addr, []byte{RegConf, (conf[0] &^ ConfModeMask) | ConfContinuous})
			}
		}
		d.Ready(s)
		<-ctx.Done()
		return nil
	}}
}
