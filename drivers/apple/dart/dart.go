// Package dart programs the Apple t6000 DART (the IOMMU in front of the
// M1 Pro's USB controllers), after m1n1's dart.c. godeep maps the board's
// whole DMA region linearly at one bus address, once, so drivers never map
// per buffer: a dma.Allocator view (Translated) gives each buffer its
// device address. Tables use 16 KB pages: an L1 table of 2048 entries per
// TTBR, each pointing at an L2 table of 2048 page entries (32 MB). One TTBR
// covers 64 GB of bus addresses; godeep uses TTBR 0 only.
package dart

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

// Registers (t8020 layout, which the t6000 DART shares).
const (
	STREAM_COMMAND  = 0x20
	STREAM_SELECT   = 0x34
	ERROR           = 0x40 // write 1 to clear
	ERROR_ADDR_LO   = 0x50
	ERROR_ADDR_HI   = 0x54
	CONFIG          = 0x60
	ENABLED_STREAMS = 0xfc
	TCR0            = 0x100 // + 4 per stream
	TTBR0           = 0x200 // + 16 per stream, + 4 per TTBR

	CMD_INVALIDATE   = 1 << 20
	CMD_BUSY         = 1 << 2
	CONFIG_LOCK      = 1 << 15
	TCR_TRANSLATE    = 1 << 7
	TTBR_VALID       = 1 << 31
	ERROR_FLAG       = 1 << 31
	PTE_VALID        = 1 << 0
	pteSubpageEnd    = 0xfff << 40 // the whole page is accessible
	PageSize         = 16384
	entries          = 2048
	ttbrSpan         = PageSize * entries * entries // 64 GB
	maxStreams       = 16
	invalidateTimout = 10 * time.Millisecond
)

func pte(pa uint64) uint64 { return (pa >> 14) << 10 } // offset field, bits 39:10

// Tables maps [Bus, Bus+Size) onto physical [Phys, Phys+Size), plus any
// fixed ranges added with Map (a coprocessor's firmware, where the device
// tree's iommu-addresses put it).
type Tables struct {
	Bus, Phys uint64
	Size      int
	alloc     *dma.Allocator
	l1        *dma.Buffer
	l2        []*dma.Buffer
	l2At      map[uint64]*dma.Buffer // by L1 index
	// mirrors are boot-loader L1 tables a locked DART walks instead of
	// l1 (AttachLocked): every L1 entry is written to them too.
	mirrors []mmio.Regs
}

// Build allocates and fills the page tables (from a, untranslated: the
// DART walks physical memory). Addresses and size must be 16 KB aligned.
func Build(a *dma.Allocator, phys uint64, size int, bus uint64) (*Tables, error) {
	t := &Tables{Bus: bus, Phys: phys, Size: size, alloc: a, l2At: map[uint64]*dma.Buffer{}}
	var err error
	if t.l1, err = a.Alloc(PageSize, PageSize); err != nil {
		return nil, err
	}
	if err := t.Map(phys, size, bus); err != nil {
		t.Free()
		return nil, err
	}
	return t, nil
}

// Map adds [bus, bus+size) -> [phys, phys+size) to the tables. It refuses
// a range that overlaps one already mapped. Call it before Attach, or
// Invalidate afterwards.
func (t *Tables) Map(phys uint64, size int, bus uint64) error {
	if phys%PageSize != 0 || bus%PageSize != 0 || size%PageSize != 0 || size <= 0 {
		return fmt.Errorf("dart: %#x+%#x at bus %#x is not 16 KB aligned", phys, size, bus)
	}
	if bus+uint64(size) > ttbrSpan {
		return fmt.Errorf("dart: bus range %#x+%#x past one TTBR", bus, size)
	}
	for off := uint64(0); off < uint64(size); off += PageSize {
		iova := bus + off
		i1, i2 := iova>>25&(entries-1), iova>>14&(entries-1)
		l2 := t.l2At[i1]
		if l2 == nil {
			var err error
			if l2, err = t.alloc.Alloc(PageSize, PageSize); err != nil {
				return err
			}
			t.l2At[i1] = l2
			t.l2 = append(t.l2, l2)
			e := pte(l2.Phys) | PTE_VALID
			binary.LittleEndian.PutUint64(t.l1.Bytes[8*i1:], e)
			for _, m := range t.mirrors {
				putEntry(m, i1, e)
			}
		}
		if binary.LittleEndian.Uint64(l2.Bytes[8*i2:])&PTE_VALID != 0 {
			return fmt.Errorf("dart: bus %#x is already mapped", iova)
		}
		binary.LittleEndian.PutUint64(l2.Bytes[8*i2:], pte(phys+off)|pteSubpageEnd|PTE_VALID)
	}
	return nil
}

// Unmap removes [bus, bus+size), which Map added. Invalidate the DART's TLB
// before the memory is used for anything else.
func (t *Tables) Unmap(size int, bus uint64) {
	for off := uint64(0); off < uint64(size); off += PageSize {
		iova := bus + off
		if l2 := t.l2At[iova>>25&(entries-1)]; l2 != nil {
			binary.LittleEndian.PutUint64(l2.Bytes[8*(iova>>14&(entries-1)):], 0)
		}
	}
}

// putEntry writes L1 entry i of a mirrored table: the high word first, so
// the valid bit (bit 0) goes in last.
func putEntry(m mmio.Regs, i, e uint64) {
	m.Write32(8*i+4, uint32(e>>32))
	m.Write32(8*i, uint32(e))
}

// Free releases the tables (only once no DART uses them). A boot loader's
// table a locked DART walks is cleared first, as Linux does on detach, so
// the DART never walks into freed memory.
func (t *Tables) Free() {
	for _, m := range t.mirrors {
		for i := uint64(0); i < entries; i++ {
			m.Write32(8*i, 0)
			m.Write32(8*i+4, 0)
		}
	}
	t.mirrors = nil
	for _, b := range append(t.l2, t.l1) {
		if b != nil {
			b.Free()
		}
	}
	t.l1, t.l2, t.l2At = nil, nil, nil
}

// Attach points stream of the DART at r at the tables and turns
// translation on: TTBR 0 valid, the others cleared, the stream enabled,
// its TLB invalidated.
func Attach(r mmio.Regs, stream int, t *Tables) error {
	if stream < 0 || stream >= maxStreams {
		return fmt.Errorf("dart: stream %d", stream)
	}
	if Locked(r) {
		return ErrLocked
	}
	ttbr := uint64(TTBR0 + 16*stream)
	r.Write32(TCR0+4*uint64(stream), 0)
	r.Write32(ttbr, TTBR_VALID|uint32(t.l1.Phys>>12)&^TTBR_VALID)
	for i := uint64(1); i < 4; i++ {
		r.Write32(ttbr+4*i, 0)
	}
	r.Write32(TCR0+4*uint64(stream), TCR_TRANSLATE)
	r.Write32(ENABLED_STREAMS, r.Read32(ENABLED_STREAMS)|1<<stream)
	if err := Invalidate(r, stream); err != nil {
		return err
	}
	if e := r.Read32(ERROR); e&ERROR_FLAG != 0 {
		r.Write32(ERROR, e) // a stale fault from before: clear it
	}
	return nil
}

// Detach turns the stream's translation off.
func Detach(r mmio.Regs, stream int) error {
	r.Write32(TCR0+4*uint64(stream), 0)
	for i := uint64(0); i < 4; i++ {
		r.Write32(TTBR0+16*uint64(stream)+4*i, 0)
	}
	return Invalidate(r, stream)
}

// ErrLocked is Attach on a DART the boot loader locked: its TTBRs and TCRs
// can't change (AttachLocked).
var ErrLocked = errors.New("dart: locked by the boot loader")

// Locked reports whether the boot loader locked the DART's configuration.
func Locked(r mmio.Regs) bool { return r.Read32(CONFIG)&CONFIG_LOCK != 0 }

// AttachLocked attaches t to stream of a DART the boot loader locked (iBoot
// locks the display coprocessor's), as Linux does
// (apple_dart_setup_translation_locked): TTBR 0 can't move, so t's L1
// entries are copied into the table it already points at, and later Map
// calls keep that table in step. mem gives access to physical memory: the
// boot loader's table is outside the DMA region. t must map whatever the
// device still uses from before (its firmware, the framebuffer: the
// device tree's iommu-addresses), since iBoot's entries are replaced.
func AttachLocked(r mmio.Regs, mem func(phys uint64) mmio.Regs, stream int, t *Tables) error {
	if stream < 0 || stream >= maxStreams {
		return fmt.Errorf("dart: stream %d", stream)
	}
	ttbr := r.Read32(TTBR0 + 16*uint64(stream))
	if ttbr&TTBR_VALID == 0 {
		return fmt.Errorf("dart: locked, and the boot loader left stream %d no table (TTBR %#x)", stream, ttbr)
	}
	m := mem(uint64(ttbr&^TTBR_VALID) << 12)
	for i := uint64(0); i < entries; i++ {
		putEntry(m, i, binary.LittleEndian.Uint64(t.l1.Bytes[8*i:]))
	}
	t.mirrors = append(t.mirrors, m)
	if err := Invalidate(r, stream); err != nil {
		return err
	}
	if e := r.Read32(ERROR); e&ERROR_FLAG != 0 {
		r.Write32(ERROR, e)
	}
	return nil
}

// AttachAny is Attach, or AttachLocked when the boot loader locked the DART.
func AttachAny(r mmio.Regs, mem func(phys uint64) mmio.Regs, stream int, t *Tables) error {
	if Locked(r) {
		return AttachLocked(r, mem, stream, t)
	}
	return Attach(r, stream, t)
}

// Invalidate flushes the DART's TLB for stream.
func Invalidate(r mmio.Regs, stream int) error {
	r.Write32(STREAM_SELECT, 1<<stream)
	r.Write32(STREAM_COMMAND, CMD_INVALIDATE)
	deadline := time.Now().Add(invalidateTimout)
	for r.Read32(STREAM_COMMAND)&CMD_BUSY != 0 {
		if time.Now().After(deadline) {
			return errors.New("dart: TLB invalidate timed out")
		}
	}
	return nil
}

// Fault reports the DART's last fault ("" if none): the error code,
// stream and address.
func Fault(r mmio.Regs) string {
	e := r.Read32(ERROR)
	if e&ERROR_FLAG == 0 {
		return ""
	}
	addr := uint64(r.Read32(ERROR_ADDR_HI))<<32 | uint64(r.Read32(ERROR_ADDR_LO))
	return fmt.Sprintf("fault %#x (stream %d) at %#x", e&0xffffff, e>>24&0xf, addr)
}
