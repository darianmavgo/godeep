package kboot

import (
	"encoding/binary"
	"fmt"

	"godeep/kernel/adt"
	"godeep/pkg/goboot/adtx"
)

// DAPFNodes are the DARTs whose device address filter the boot loader has to
// program, with the "reg" entry that holds the filter (m1n1 dapf.c
// dapf_entries). The ISP's is the likely reason its firmware never wrote the
// first magic number on GoBoot boots up to 2026-12-15 while it starts under
// m1n1 on the same Mac. Not yet confirmed by a native boot.
var DAPFNodes = []struct {
	Path string
	Reg  int
}{
	{"/arm-io/dart-aop", 1}, {"/arm-io/dart-mtp", 1}, {"/arm-io/dart-pmp", 1},
	{"/arm-io/dart-isp", 5}, {"/arm-io/dart-isp0", 5},
	{"/arm-io/dart-ave0", 3}, // Aurora's m1n1 programs it on this Mac
}

// DAPFWrite is one register write, at an offset from the filter's base.
type DAPFWrite struct {
	Off  uint64
	Val  uint64
	Wide bool // a 64-bit register
}

// dapfStride is the size of one filter entry's registers.
const dapfStride = 0x40

// DAPFWrites turns a DART node's filter table into the register writes that
// program it, in m1n1's order: each entry's control word goes in last, except
// that the t8110 layout has one more register after it.
func DAPFWrites(n *adt.Node) ([]DAPFWrite, error) {
	switch {
	case adtx.Compatible(n, "dart,t8020"), adtx.Compatible(n, "dart,t6000"):
		// struct dapf_t8020_config: start, end, unk1, r0_hi, r0_lo, unk2, r4
		return dapfWrites(n, "filter-data-instance-0", []int{0x18}, 0x11, 0x14, -1)
	case adtx.Compatible(n, "dart,t8110"):
		// struct dapf_t8110_config: start, end, r20, unk1, r4, unk2[5], unk3,
		// r0_hi, r0_lo, unk4; newer trees pad it by 4 bytes.
		return dapfWrites(n, "dapf-instance-0", []int{0x34, 0x38}, 0x31, 0x18, 0x10)
	}
	return nil, fmt.Errorf("kboot: %s: unknown DAPF type", n.Path)
}

// dapfWrites decodes prop with the first entry size that divides it. hi is the
// offset of the r0_hi byte (r0_lo follows it); r20 is negative if the layout
// has no such register.
func dapfWrites(n *adt.Node, prop string, sizes []int, hi, r4, r20 int) ([]DAPFWrite, error) {
	v, ok := n.Prop(prop)
	if !ok || len(v) == 0 {
		return nil, fmt.Errorf("kboot: %s has no %s", n.Path, prop)
	}
	size := 0
	for _, s := range sizes {
		if len(v)%s == 0 {
			size = s
			break
		}
	}
	if size == 0 {
		return nil, fmt.Errorf("kboot: %s: %s is %d bytes", n.Path, prop, len(v))
	}
	le := binary.LittleEndian
	var out []DAPFWrite
	for i := 0; i < len(v)/size; i++ {
		e, base := v[i*size:(i+1)*size], uint64(i)*dapfStride
		out = append(out,
			DAPFWrite{Off: base + 0x04, Val: uint64(le.Uint32(e[r4:]))},
			DAPFWrite{Off: base + 0x08, Val: le.Uint64(e), Wide: true},
			DAPFWrite{Off: base + 0x10, Val: le.Uint64(e[8:]), Wide: true},
			DAPFWrite{Off: base, Val: uint64(uint32(e[hi])<<4 | uint32(e[hi+1]))},
		)
		if r20 >= 0 {
			out = append(out, DAPFWrite{Off: base + 0x20, Val: uint64(le.Uint32(e[r20:]))})
		}
	}
	return out, nil
}
