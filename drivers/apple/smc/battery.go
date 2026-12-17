package smc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
)

// The battery beyond its percentage, with the keys Linux's macsmc-power
// uses.

// Battery is one reading; a number the SMC didn't give is 0.
type Battery struct {
	Percent   int
	Charging  bool
	External  bool // a charger is connected
	Cycles    int
	Health    int // percent of the design capacity it still holds
	Minutes   int // until empty, or full while charging
	Limit     int // percent it charges to; 0: this SMC has no limit
	LidClosed bool
}

func (s *SMC) u16(ctx context.Context, key string) (int, error) {
	b, err := s.Read(ctx, key, 2)
	if err != nil {
		return 0, err
	}
	if len(b) < 2 {
		return 0, fmt.Errorf("smc: %s has %d bytes", key, len(b))
	}
	return int(binary.LittleEndian.Uint16(b)), nil
}

// Battery reads it. It asks the SMC a dozen times: for a person who looks,
// not for every tick.
func (s *SMC) Battery(ctx context.Context) (Battery, error) {
	pct, charging, lid, ok := s.PowerStatus()
	if !ok {
		return Battery{}, errors.New("smc: no battery")
	}
	b := Battery{Percent: pct, Charging: charging, LidClosed: lid, External: s.External()}
	b.Cycles, _ = s.u16(ctx, "B0CT")
	full, _ := s.u16(ctx, "B0FC")
	design, _ := s.u16(ctx, "B0DC")
	b.Health = health(full, design)
	key := "B0TE"
	if charging {
		key = "B0TF"
	}
	if m, err := s.u16(ctx, key); err == nil && m < 0xffff {
		b.Minutes = m
	}
	b.Limit, _ = s.ChargeLimit(ctx)
	return b, ctx.Err()
}

func health(full, design int) int {
	if full <= 0 || design <= 0 {
		return 0
	}
	return min(100, (100*full+design/2)/design)
}

// The charge limit, as macsmc-power sets it: CHWA is a flag for 80 %;
// SMCs without it have CHLS, the percentage in the low byte, and bit 8 to
// go down to it when the battery is fuller.
const (
	chwaLimit = 80
	chlsMin   = 10
	chlsDown  = 0x100
)

var errNoLimit = errors.New("smc: this Mac's SMC has no charge limit")

// ChargeLimit is the percentage the battery charges to.
func (s *SMC) ChargeLimit(ctx context.Context) (int, error) {
	if b, err := s.Read(ctx, "CHWA", 1); err == nil && len(b) == 1 {
		if b[0] != 0 {
			return chwaLimit, nil
		}
		return 100, nil
	}
	v, err := s.u16(ctx, "CHLS")
	if err != nil {
		return 0, errNoLimit
	}
	return fromCHLS(v), nil
}

func fromCHLS(v int) int {
	if p := v & 0xff; p >= chlsMin && p < 100 {
		return p
	}
	return 100
}

// toCHLS is what to write for percent; 0 is no limit.
func toCHLS(percent int) int {
	if percent >= 100 {
		return 0
	}
	return chlsDown | max(percent, chlsMin)
}

// SetChargeLimit makes the battery stop charging at percent: 80, or 100
// for no limit.
func (s *SMC) SetChargeLimit(ctx context.Context, percent int) error {
	if percent != chwaLimit && percent != 100 {
		return fmt.Errorf("smc: a charge limit is %d or 100 percent", chwaLimit)
	}
	if _, err := s.Read(ctx, "CHWA", 1); err == nil {
		return s.WriteFlag(ctx, "CHWA", percent == chwaLimit)
	}
	if _, err := s.Read(ctx, "CHLS", 2); err != nil {
		return errNoLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sram.Write32(s.shmem, uint32(toCHLS(percent))) // 2 bytes, little-endian
	_, err := s.cmd(ctx, msgWriteKey, Key("CHLS"), 2, 0)
	return err
}
