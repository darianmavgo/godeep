// Package hv is the portable core of GoBoot's hypervisor, after m1n1's
// src/hv (hv_vm.c, hv_exc.c, hv.h): stage-2 translation tables in m1n1's
// 16 KB layout, with its software entries for hooked (trapped) ranges;
// data-abort decoding and the emulation of the load/store instructions a
// guest uses on MMIO; and the MMIO trace events the proxy client reads.
//
// Running a guest also needs EL2 entry/exit code (guest register save and
// restore, lower-EL vectors, ERET) in board/goboot. That isn't built: see
// cmd/goboot/README.md "Proxy and hypervisor".
package hv

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Stage-2 layout (hv_vm.c): 16 KB granule; L3 pages of 16 KB (11 index
// bits), L2 blocks of 32 MB (11 bits), and above 36 bits of IPA an L1
// level (8 bits) that only holds tables.
const (
	PageSize = 0x4000
	l3Shift  = 14
	l2Shift  = 25
	l1Shift  = 36
	l2Bits   = 11
	l3Bits   = 11
	l1Bits   = 8
	tableLen = 1 << l2Bits * 8 // 16 KB: one page per table

	pteValid = 1 << 0
	pteType  = 1 << 1 // table (above L3) or page (at L3)
	pteAF    = 1 << 10
	pteSH    = 3 << 8
	pteRW    = 3 << 6
	pteRO    = 1 << 6
	pteAttr  = 0xf << 2 // MemAttr 1111: whatever stage 1 says

	targetMask = 0x3_ffff_ffff_c000 // bits 49:14

	// Software entries (not valid: the guest faults on them).
	SpteTraceRead  = 1 << 63
	SpteTraceWrite = 1 << 62
	SpteTraceUnbuf = 1 << 61
	spteTypeShift  = 50
	spteTypeMask   = 7 << spteTypeShift
	SpteMap        = 0 // mapped, but trapped for tracing
	SpteHook       = 1 // a GoBoot handler emulates it
	SpteProxyR     = 2 // the proxy client handles reads
	SpteProxyW     = 3
	SpteProxyRW    = 4
)

// Table is a stage-2 table tree in an arena of physical memory: Mem is
// the arena's bytes, Base its physical address (what the MMU walks).
type Table struct {
	Mem     []byte
	Base    uint64
	IPABits int // 36..44 (m1n1: min(44, the CPU's PA range))
	next    uint64
	root    uint64
}

// New starts an empty tree.
func New(mem []byte, base uint64, ipaBits int) (*Table, error) {
	if base%PageSize != 0 || len(mem) < tableLen {
		return nil, errors.New("hv: arena not page aligned or too small")
	}
	if ipaBits < 32 || ipaBits > 44 {
		return nil, fmt.Errorf("hv: %d-bit IPA", ipaBits)
	}
	t := &Table{Mem: mem, Base: base, IPABits: ipaBits}
	r, err := t.alloc()
	t.root = r
	return t, err
}

// Root is VTTBR_EL2's base address.
func (t *Table) Root() uint64 { return t.root }

// VTCR is VTCR_EL2 for the tree: PS from parange (ID_AA64MMFR0_EL1
// PARange), 16 KB granule, inner shareable cacheable walks, start level.
func (t *Table) VTCR(parange uint64) uint64 {
	sl0 := uint64(1)
	if t.IPABits > 36 {
		sl0 = 2
	}
	return parange<<16 | 2<<14 | 3<<12 | 1<<10 | 1<<8 | sl0<<6 | uint64(64-t.IPABits)
}

func (t *Table) alloc() (uint64, error) {
	if t.next+tableLen > uint64(len(t.Mem)) {
		return 0, errors.New("hv: stage-2 arena full")
	}
	o := t.next
	t.next += tableLen
	clear(t.Mem[o : o+tableLen])
	return t.Base + o, nil
}

func (t *Table) get(table uint64, i uint64) uint64 {
	return binary.LittleEndian.Uint64(t.Mem[table-t.Base+8*i:])
}

func (t *Table) set(table uint64, i uint64, v uint64) {
	binary.LittleEndian.PutUint64(t.Mem[table-t.Base+8*i:], v)
}

func isTable(e uint64) bool { return e&pteValid != 0 && e&pteType != 0 }

// l2 returns the L2 table for ipa, making it if needed.
func (t *Table) l2(ipa uint64) (uint64, error) {
	if t.IPABits <= 36 {
		return t.root, nil
	}
	i := ipa >> l1Shift & (1<<l1Bits - 1)
	e := t.get(t.root, i)
	if isTable(e) {
		return e & targetMask, nil
	}
	n, err := t.alloc()
	if err != nil {
		return 0, err
	}
	t.set(t.root, i, n|pteType|pteValid)
	return n, nil
}

// l3 returns the L3 table for ipa, splitting an L2 block if one is there.
func (t *Table) l3(ipa uint64) (uint64, error) {
	l2, err := t.l2(ipa)
	if err != nil {
		return 0, err
	}
	i := ipa >> l2Shift & (1<<l2Bits - 1)
	e := t.get(l2, i)
	if isTable(e) {
		return e & targetMask, nil
	}
	n, err := t.alloc()
	if err != nil {
		return 0, err
	}
	if e != 0 {
		// Split: the block's 2048 pages, same attributes.
		incr, pe := uint64(0), e
		switch {
		case e&pteValid != 0:
			pe |= pteType
			incr = PageSize
		case e&spteTypeMask == SpteMap<<spteTypeShift:
			incr = PageSize
		}
		for j := uint64(0); j < 1<<l3Bits; j++ {
			t.set(n, j, pe+j*incr)
		}
	}
	t.set(l2, i, n|pteType|pteValid)
	return n, nil
}

func (t *Table) check(ipa, size uint64) error {
	if ipa%PageSize != 0 || size%PageSize != 0 || size == 0 {
		return fmt.Errorf("hv: %#x+%#x not 16 KB aligned", ipa, size)
	}
	if ipa+size > 1<<t.IPABits || ipa+size < ipa {
		return fmt.Errorf("hv: %#x+%#x beyond the %d-bit IPA space", ipa, size, t.IPABits)
	}
	return nil
}

// put writes entries for [ipa, ipa+size): L2 blocks where aligned, else
// pages. incr is how much the target advances per byte of IPA (1 for a
// mapping, 0 for a hook entry that is the same everywhere).
func (t *Table) put(ipa, size, e uint64, incr uint64, hw bool) error {
	if err := t.check(ipa, size); err != nil {
		return err
	}
	const block = 1 << l2Shift
	for size > 0 {
		if ipa%block == 0 && size >= block && (incr == 0 || (e&targetMask)%block == 0) {
			l2, err := t.l2(ipa)
			if err != nil {
				return err
			}
			t.set(l2, ipa>>l2Shift&(1<<l2Bits-1), e) // a block: type bit clear
			ipa, size, e = ipa+block, size-block, e+incr*block
			continue
		}
		l3, err := t.l3(ipa)
		if err != nil {
			return err
		}
		pe := e
		if hw {
			pe |= pteType // a page at L3
		}
		t.set(l3, ipa>>l3Shift&(1<<l3Bits-1), pe)
		ipa, size, e = ipa+PageSize, size-PageSize, e+incr*PageSize
	}
	return nil
}

// Map passes [ipa, ipa+size) through to pa, read-write.
func (t *Table) Map(ipa, pa, size uint64) error {
	if pa%PageSize != 0 {
		return fmt.Errorf("hv: target %#x not 16 KB aligned", pa)
	}
	return t.put(ipa, size, pa|pteAF|pteSH|pteRW|pteAttr|pteValid, 1, true)
}

// MapRO passes [ipa, ipa+size) through to pa, read-only (writes trap).
func (t *Table) MapRO(ipa, pa, size uint64) error {
	if pa%PageSize != 0 {
		return fmt.Errorf("hv: target %#x not 16 KB aligned", pa)
	}
	return t.put(ipa, size, pa|pteAF|pteSH|pteRO|pteAttr|pteValid, 1, true)
}

// Trace maps [ipa, ipa+size) to pa but traps every access so it can be
// logged (SPTE_MAP with trace bits), then performed.
func (t *Table) Trace(ipa, pa, size uint64, flags uint64) error {
	if flags&(SpteTraceRead|SpteTraceWrite) == 0 {
		return errors.New("hv: Trace without SpteTraceRead or SpteTraceWrite")
	}
	if pa%PageSize != 0 {
		return fmt.Errorf("hv: target %#x not 16 KB aligned", pa)
	}
	return t.put(ipa, size, pa|SpteMap<<spteTypeShift|flags&(SpteTraceRead|SpteTraceWrite|SpteTraceUnbuf), 1, false)
}

// Hook traps [ipa, ipa+size) to handler id (SPTE_HOOK; m1n1 stores a
// function pointer, GoBoot an index into its hook table) or to the proxy
// (kind SpteProxyR/W/RW, id passed to the client).
func (t *Table) Hook(ipa, size uint64, kind int, id uint32) error {
	if kind < SpteHook || kind > SpteProxyRW {
		return fmt.Errorf("hv: hook kind %d", kind)
	}
	e := uint64(kind)<<spteTypeShift | uint64(id)<<l3Shift
	return t.put(ipa, size, e, 0, false)
}

// Entry is what Lookup finds.
type Entry struct {
	Mapped   bool // a hardware mapping: the guest doesn't trap
	ReadOnly bool
	Kind     int    // software entries: SpteMap, SpteHook, SpteProxy*
	PA       uint64 // Mapped, or SpteMap: where the access goes
	ID       uint32 // hooks
	Trace    uint64 // SpteTrace* bits
}

// Lookup translates one IPA (hv_pt_walk).
func (t *Table) Lookup(ipa uint64) (Entry, bool) {
	if ipa >= 1<<t.IPABits {
		return Entry{}, false
	}
	l2 := t.root
	if t.IPABits > 36 {
		e := t.get(t.root, ipa>>l1Shift&(1<<l1Bits-1))
		if !isTable(e) {
			return Entry{}, false
		}
		l2 = e & targetMask
	}
	e := t.get(l2, ipa>>l2Shift&(1<<l2Bits-1))
	off := ipa & (1<<l2Shift - 1)
	if isTable(e) {
		e = t.get(e&targetMask, ipa>>l3Shift&(1<<l3Bits-1))
		off = ipa & (PageSize - 1)
	}
	if e == 0 {
		return Entry{}, false
	}
	if e&pteValid != 0 {
		return Entry{Mapped: true, ReadOnly: e&pteRW == pteRO, PA: e&targetMask + off}, true
	}
	en := Entry{Kind: int(e & spteTypeMask >> spteTypeShift), Trace: e & (SpteTraceRead | SpteTraceWrite | SpteTraceUnbuf)}
	if en.Kind == SpteMap {
		en.PA = e&targetMask + off
	} else {
		en.ID = uint32(e & targetMask >> l3Shift)
	}
	return en, true
}
