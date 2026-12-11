// Package mcc is the t6000 memory cache controller as m1n1 uses it
// (src/mcc.c mcc_init_t6000, mcc_unmap_carveouts, mcc_enable_cache): the
// TrustZone carveouts the CPU must never touch (GoBoot unmaps them and
// kboot reserves them) and the system-level cache, turned on before the
// kernel runs.
package mcc

import (
	"errors"
	"fmt"
	"time"

	"godeep/kernel/adt"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/adtx"
)

const (
	planes       = 4
	planeStride  = 0x40000
	globalOffset = 0x100000
	dcsOffset    = 0x200000
	dcsStride    = 0x200000

	cacheEnable = 0x1c00
	cacheStatus = 0x1c04
	cacheWays   = 12
	statusMask  = 0x1f<<9 | 0x1f<<4
	statusVal   = cacheWays<<9 | cacheWays<<4

	// t8103_tz_regs (t6000 uses them)
	tzCount  = 4
	tzStride = 0x10
	tzStart  = 0x6a0
	tzEnd    = 0x6a4
	tzEnable = 0x6a8
)

// MCC is the controller instances.
type MCC struct {
	Bases []uint64 // each instance's reg base; planes at base + plane*stride
}

// Carveout is a protected range.
type Carveout struct{ Base, Size uint64 }

// FromADT reads /arm-io/mcc (compatible mcc,t6000).
func FromADT(root *adt.Node) (*MCC, error) {
	n := root.Find("/arm-io/mcc")
	if n == nil {
		return nil, errors.New("mcc: no /arm-io/mcc")
	}
	if !adtx.Compatible(n, "mcc,t6000") {
		return nil, fmt.Errorf("mcc: %v is not mcc,t6000", n.Strings("compatible"))
	}
	reg, _ := n.Prop("reg")
	m := &MCC{}
	for i := 0; i < len(reg)/16; i++ {
		a, _, err := adtx.Reg(n, "reg", i)
		if err != nil {
			return nil, err
		}
		m.Bases = append(m.Bases, a)
	}
	if len(m.Bases) == 0 {
		return nil, errors.New("mcc: no instances")
	}
	return m, nil
}

func (m *MCC) plane(i, p int) uint64 { return m.Bases[i] + uint64(p)*planeStride }

// Carveouts reads the enabled TZ regions from instance 0, plane 0 (all
// match). Bounds are page numbers within RAM; ramBase is DRAM's start.
func (m *MCC) Carveouts(bus mmio.Regs, ramBase uint64) []Carveout {
	var out []Carveout
	for i := 0; i < tzCount; i++ {
		off := uint64(i * tzStride)
		p := m.plane(0, 0)
		start := uint64(bus.Read32(p + tzStart + off))
		end := uint64(bus.Read32(p + tzEnd + off))
		if bus.Read32(p+tzEnable+off) == 0 || start == 0 || start == end {
			continue
		}
		out = append(out, Region(start, end, ramBase))
	}
	return out
}

// Region turns TZ bounds (first and last page) into an address range.
func Region(start, end, ramBase uint64) Carveout {
	s := start<<12 | ramBase
	e := (end+1)<<12 | ramBase
	return Carveout{s, e - s}
}

// EnableCache turns the system-level cache on in every plane.
func (m *MCC) EnableCache(bus mmio.Regs) error {
	var first error
	for i := range m.Bases {
		for p := 0; p < planes; p++ {
			a := m.plane(i, p)
			bus.Write32(a+cacheEnable, cacheWays)
			deadline := time.Now().Add(10 * time.Millisecond)
			for bus.Read32(a+cacheStatus)&statusMask != statusVal {
				if time.Now().After(deadline) {
					if first == nil {
						first = fmt.Errorf("mcc %d plane %d: cache status %#x", i, p, bus.Read32(a+cacheStatus))
					}
					break
				}
			}
		}
	}
	return first
}
