package dart

import (
	"errors"
	"fmt"
	"time"

	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// The newer DARTs of the M1 Pro ("apple,t8110-dart": ProRes, the video
// decoder, the scaler, the Thunderbolt PCIe tunnels) walk the same page
// tables through different registers (Linux's apple-dart.c). Offsets that
// mean one thing on a t6000 DART mean another here (0x200 is TTBR0 there
// and PROTECT here), so each kind needs its own calls.
const (
	T8110_TLB_CMD        = 0x80
	T8110_ERROR          = 0x100 // write 1 to clear
	T8110_ERROR_MASK     = 0x104
	T8110_ERROR_ADDR_LO  = 0x170
	T8110_ERROR_ADDR_HI  = 0x174
	T8110_PROTECT        = 0x200
	T8110_ENABLE_STREAMS = 0xc00  // + 4 per 32 streams
	T8110_TCR            = 0x1000 // + 4 per stream
	T8110_TTBR           = 0x1400 // + 4 per stream

	T8110_TLB_BUSY      = 1 << 31
	T8110_TLB_FLUSH_SID = 1 << 8
	T8110_PROTECT_TTBR  = 1 << 0
	T8110_TCR_TRANSLATE = 1 << 0
	T8110_TTBR_VALID    = 1 << 0
)

// The device tree's names for the two kinds.
const (
	T8110Compatible = "apple,t8110-dart"
	T6000Compatible = "apple,t6000-dart"
)

// Tunable is one register setting the boot loader passes on from Apple's
// device tree: the bits in Mask become Value.
type Tunable struct{ Offset, Mask, Value uint32 }

// T8110 is one such DART.
type T8110 struct {
	Regs     mmio.Regs
	Tunables []Tunable
}

// T8110FromFDT returns the tunables of the DART in front of n's first
// stream, and whether it is a t8110 one. Some t6000 DARTs (the JPEG
// engines') name t8110 as well, second: they have the t6000 registers.
func T8110FromFDT(n *fdt.Node) ([]Tunable, bool) {
	refs, err := n.Refs("iommus", "#iommu-cells")
	if err != nil || len(refs) == 0 || !refs[0].Node.Compatible(T8110Compatible) || refs[0].Node.Compatible(T6000Compatible) {
		return nil, false
	}
	return tunables(refs[0].Node), true
}

// T6000FromFDT is the same for the DARTs that Attach is for.
func T6000FromFDT(n *fdt.Node) ([]Tunable, bool) {
	refs, err := n.Refs("iommus", "#iommu-cells")
	if err != nil || len(refs) == 0 || !refs[0].Node.Compatible(T6000Compatible) {
		return nil, false
	}
	return tunables(refs[0].Node), true
}

func tunables(n *fdt.Node) []Tunable {
	var out []Tunable
	v := n.U32s("apple,tunable")
	for ; len(v) >= 3; v = v[3:] {
		if v[0]%4 == 0 && v[0] < 0x4000 {
			out = append(out, Tunable{v[0], v[1], v[2]})
		}
	}
	return out
}

// Tune applies tunables to the DART at r, before Attach.
func Tune(r mmio.Regs, tunables []Tunable) {
	for _, x := range tunables {
		old := r.Read32(uint64(x.Offset))
		if v := old&^x.Mask | x.Value; v != old {
			r.Write32(uint64(x.Offset), v)
		}
	}
}

// Attach applies the tunables and points stream at t's tables, with every
// other stream's translation off (they can reach nothing).
func (d *T8110) Attach(stream int, t *Tables) error {
	if stream < 0 || stream >= maxStreams {
		return fmt.Errorf("dart: stream %d", stream)
	}
	r := d.Regs
	if r.Read32(T8110_PROTECT)&T8110_PROTECT_TTBR != 0 {
		return ErrLocked
	}
	Tune(r, d.Tunables)
	for s := uint64(0); s < maxStreams; s++ {
		r.Write32(T8110_TCR+4*s, 0)
		r.Write32(T8110_TTBR+4*s, 0)
	}
	s := uint64(stream)
	r.Write32(T8110_ENABLE_STREAMS, 0xffffffff) // TCR does the isolating
	r.Write32(T8110_TTBR+4*s, uint32(t.l1.Phys>>14)<<2|T8110_TTBR_VALID)
	r.Write32(T8110_TCR+4*s, T8110_TCR_TRANSLATE)
	if e := r.Read32(T8110_ERROR); e&ERROR_FLAG != 0 {
		r.Write32(T8110_ERROR, e) // a stale fault from before
	}
	r.Write32(T8110_ERROR_MASK, 0)
	return d.Invalidate(stream)
}

// Share points one more stream at t's tables, after Attach: for a device
// that uses several.
func (d *T8110) Share(stream int, t *Tables) error {
	if stream < 0 || stream >= maxStreams {
		return fmt.Errorf("dart: stream %d", stream)
	}
	s := uint64(stream)
	d.Regs.Write32(T8110_TTBR+4*s, uint32(t.l1.Phys>>14)<<2|T8110_TTBR_VALID)
	d.Regs.Write32(T8110_TCR+4*s, T8110_TCR_TRANSLATE)
	return d.Invalidate(stream)
}

// Detach turns the stream's translation off.
func (d *T8110) Detach(stream int) error {
	d.Regs.Write32(T8110_TCR+4*uint64(stream), 0)
	d.Regs.Write32(T8110_TTBR+4*uint64(stream), 0)
	return d.Invalidate(stream)
}

// Invalidate flushes the TLB for stream.
func (d *T8110) Invalidate(stream int) error {
	d.Regs.Write32(T8110_TLB_CMD, T8110_TLB_FLUSH_SID|uint32(stream))
	deadline := time.Now().Add(invalidateTimout)
	for d.Regs.Read32(T8110_TLB_CMD)&T8110_TLB_BUSY != 0 {
		if time.Now().After(deadline) {
			return errors.New("dart: TLB invalidate timed out")
		}
	}
	return nil
}

// Fault reports the last fault ("" if none).
func (d *T8110) Fault() string {
	e := d.Regs.Read32(T8110_ERROR)
	if e&ERROR_FLAG == 0 {
		return ""
	}
	addr := uint64(d.Regs.Read32(T8110_ERROR_ADDR_HI))<<32 | uint64(d.Regs.Read32(T8110_ERROR_ADDR_LO))
	return fmt.Sprintf("fault %#x (stream %d) at %#x", e&0x7fff, e>>20&0xff, addr)
}
