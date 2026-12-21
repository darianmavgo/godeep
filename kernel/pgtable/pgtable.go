// Package pgtable builds arm64 stage-1 translation tables, identity mapped
// (VA == PA, as the godeep runtime expects), with either granule:
//
//	4 KB   48-bit addresses (TCR_EL1.T0SZ = 16), root at level 0, blocks of 1 GB and 2 MB
//	16 KB  47-bit addresses (T0SZ = 17), root at level 1, blocks of 32 MB
//
// arch/arm64's own MMU code starts at level 1 with a 39-bit address space, so it
// can only map the first 512 GB. Apple M1 Pro RAM starts at 0x100_0000_0000
// (1 TB), which needs a level-0 table: that's what this package adds.
//
// It runs before the Go runtime exists (the board's Hwinit0), so it must not
// allocate: no slices that grow, no fmt, no interfaces holding values.
package pgtable

// Attr is what a range of memory is mapped as.
type Attr uint8

const (
	Device     Attr = iota // Device-nGnRnE, execute-never (MMIO; anything not listed)
	Normal                 // cacheable memory, execute-never (heap, DMA buffers)
	NormalExec             // cacheable memory, executable (kernel text, vectors)
	Unmapped               // invalid: faults on access
	NormalNC               // non-cacheable memory, execute-never (framebuffers, firmware RAM)
)

// Descriptor bits (ARM ARM D8.3). Attribute indexes match MAIR, see MAIR.
const (
	descValid = 1 << 0
	descTable = 0b11 // level 0-2 table, or level 3 page
	descBlock = 0b01 // level 1-2 block

	attrIdxShift = 2
	shInner      = 0b11 << 8
	shOuter      = 0b10 << 8
	af           = 1 << 10
	pxn          = 1 << 53
	uxn          = 1 << 54

	OutputMask = 0x0000_ffff_ffff_f000

	mairDevice   = 0 // index 0: Device-nGnRnE (0x00)
	mairNormal   = 1 // index 1: Normal, inner/outer write-back (0xff)
	mairNormalNC = 2 // index 2: Normal, non-cacheable (0x44)

	// MAIR is the MAIR_EL1 value these descriptors assume. The early boot
	// map in the boards' entry code uses the same value.
	MAIR = 0x44<<(8*mairNormalNC) | 0xff<<(8*mairNormal) | 0x00<<(8*mairDevice)
)

// Granule is the size of a page and of a table.
type Granule uint8

const (
	Granule4K  Granule = iota
	Granule16K         // what Apple's cores are made for
)

// Size in bytes.
func (g Granule) Size() uint64 {
	if g == Granule16K {
		return 16 << 10
	}
	return 4 << 10
}

// entries of a table.
func (g Granule) entries() uint64 { return g.Size() / 8 }

// root is the level translation starts at.
func (g Granule) root() int {
	if g == Granule16K {
		return 1
	}
	return 0
}

// shift: an entry at lvl covers 1<<shift bytes.
func (g Granule) shift(lvl int) uint {
	if g == Granule16K {
		return uint(47 - 11*lvl) // 36 (64 GB), 25 (32 MB), 14
	}
	return uint(39 - 9*lvl) // 39 (512 GB), 30 (1 GB), 21 (2 MB), 12
}

// TCR returns the TCR_EL1 value for g's tables, given PARange.
func (g Granule) TCR(parange uint64) uint64 {
	v := TCR(parange)
	if g == Granule16K {
		v = v&^0x3f | 17 | 0b10<<14
	}
	return v
}

// TCR returns the TCR_EL1 value for 4 KB tables, given the CPU's physical
// address size field (ID_AA64MMFR0_EL1.PARange, bits 3:0).
func TCR(parange uint64) uint64 {
	if parange > 0b110 {
		parange = 0b101 // 48 bits
	}
	return parange<<32 | // IPS
		1<<23 | // EPD1: no TTBR1 walks
		0b00<<14 | // TG0: 4 KB
		0b11<<12 | // SH0: inner shareable
		0b01<<10 | // ORGN0: write-back
		0b01<<8 | // IRGN0: write-back
		16 // T0SZ: 48-bit VA
}

func leafBits(a Attr) uint64 {
	switch a {
	case Normal:
		return af | shInner | mairNormal<<attrIdxShift | pxn | uxn
	case NormalExec:
		return af | shInner | mairNormal<<attrIdxShift
	case NormalNC:
		return af | shOuter | mairNormalNC<<attrIdxShift | pxn | uxn
	default:
		return af | shOuter | mairDevice<<attrIdxShift | pxn | uxn
	}
}

// NilGuard is the size of the range at address 0 that boards leave
// Unmapped. Go's nil checks are loads that must fault: the compiler drops
// explicit checks for field and index offsets below 4 KB, relying on the
// zero page faulting. Mapped (Device memory on the
// Mac), a nil read returns garbage, or takes the whole machine down with an
// SError, instead of panicking in the goroutine that did it.
const NilGuard = 0x10000

// Memory is where tables are written (physical memory with the MMU off).
type Memory interface {
	Read64(addr uint64) uint64
	Write64(addr uint64, v uint64)
}

// Region is a mapped range; bounds must be aligned to the granule.
type Region struct {
	Start, End uint64
	Attr       Attr
}

// MaxRegions is how many regions a Builder takes (fixed: no allocation).
// applem1's boot map can use about 23: the usual ranges, the spin-table
// split, and the framebuffer plus the GPU's write-back UAT regions split
// out of the Normal-NC windows.
const MaxRegions = 32

// Builder lays out tables in an arena of physical memory.
type Builder struct {
	Mem     Memory
	Granule Granule
	// Arena for tables: [ArenaNext, ArenaEnd), aligned to the granule.
	ArenaNext, ArenaEnd uint64
	// Limit: addresses [0, Limit) are mapped (Device unless a region says
	// otherwise); above it everything faults. Rounded up to 512 GB (64 GB with
	// the 16 KB granule).
	Limit uint64
	// Regions, sorted by Start, non-overlapping.
	Regions [MaxRegions]Region
	// pagesOnly[i] forces level-3 page descriptors (no L1/L2 block descriptors)
	// for Regions[i]. Set via AddPages.
	pagesOnly [MaxRegions]bool
	N         int
	// SplitMemoryGB: memory (anything but Device and Unmapped) is never
	// mapped with a 1 GB level-1 block, only 2 MB blocks and pages. GoBoot
	// falls back to it when the MMU refuses one of its level-1 blocks.
	SplitMemoryGB bool
}

// Error is a static error (no allocation).
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrArena     = Error("pgtable: out of table arena")
	ErrAlign     = Error("pgtable: region not aligned to a page")
	ErrOrder     = Error("pgtable: regions overlap or are unsorted")
	ErrTooMany   = Error("pgtable: too many regions")
	ErrLimit     = Error("pgtable: limit beyond the address space")
	ErrArenaSize = Error("pgtable: arena not aligned to a page")
)

// Add appends a region.
func (b *Builder) Add(start, end uint64, a Attr) error {
	return b.add(start, end, a, false)
}

// AddPages appends a region that must be mapped with level-3 page descriptors
// rather than level-1 or level-2 block descriptors.
func (b *Builder) AddPages(start, end uint64, a Attr) error {
	return b.add(start, end, a, true)
}

func (b *Builder) add(start, end uint64, a Attr, pages bool) error {
	if b.N == MaxRegions {
		return ErrTooMany
	}
	if (start|end)&(b.Granule.Size()-1) != 0 || end <= start {
		return ErrAlign
	}
	if b.N > 0 && start < b.Regions[b.N-1].End {
		return ErrOrder
	}
	b.Regions[b.N] = Region{start, end, a}
	b.pagesOnly[b.N] = pages
	b.N++
	return nil
}

// attrRange reports the attribute of [addr, end) if uniform; split=true if
// the range crosses a region boundary; pages=true if the enclosing region
// requires level-3 page descriptors.
func (b *Builder) attrRange(addr, end uint64) (a Attr, split, pages bool) {
	a = Device
	for i := 0; i < b.N; i++ {
		r := b.Regions[i]
		if end <= r.Start || addr >= r.End {
			continue // disjoint
		}
		if addr >= r.Start && end <= r.End {
			return r.Attr, false, b.pagesOnly[i]
		}
		return 0, true, false
	}
	return a, false, false
}

func (b *Builder) alloc() (uint64, error) {
	size := b.Granule.Size()
	if b.ArenaNext+size > b.ArenaEnd {
		return 0, ErrArena
	}
	t := b.ArenaNext
	b.ArenaNext += size
	for i := uint64(0); i < size/8; i++ {
		b.Mem.Write64(t+8*i, 0)
	}
	return t, nil
}

// Build writes the tables and returns the root's address (TTBR0_EL1).
func (b *Builder) Build() (uint64, error) {
	if (b.ArenaNext|b.ArenaEnd)&(b.Granule.Size()-1) != 0 {
		return 0, ErrArenaSize
	}
	lvl := b.Granule.root()
	shift := b.Granule.shift(lvl)
	if b.Limit > b.Granule.entries()<<shift {
		return 0, ErrLimit
	}
	root, err := b.alloc()
	if err != nil {
		return 0, err
	}
	for i := uint64(0); i<<shift < b.Limit; i++ {
		next, err := b.alloc()
		if err != nil {
			return 0, err
		}
		b.Mem.Write64(root+8*i, next|descTable)
		if err := b.fill(next, i<<shift, lvl+1); err != nil {
			return 0, err
		}
	}
	return root, nil
}

// fill populates the table at t covering base.. at level lvl (1, 2 or 3).
func (b *Builder) fill(t, base uint64, lvl int) error {
	shift := b.Granule.shift(lvl)
	for i := uint64(0); i < b.Granule.entries(); i++ {
		addr := base + i<<shift
		end := addr + 1<<shift
		a, split, pages := b.attrRange(addr, end)
		if b.SplitMemoryGB && lvl == 1 && a != Device && a != Unmapped {
			split = true
		}
		if pages && lvl < 3 && a != Unmapped {
			split = true
		}
		if split && lvl == 3 {
			return ErrAlign // unreachable with aligned regions
		}
		switch {
		case split:
			next, err := b.alloc()
			if err != nil {
				return err
			}
			b.Mem.Write64(t+8*i, next|descTable)
			if err := b.fill(next, addr, lvl+1); err != nil {
				return err
			}
		case a == Unmapped:
			b.Mem.Write64(t+8*i, 0)
		case lvl == 3:
			b.Mem.Write64(t+8*i, addr|leafBits(a)|descTable) // L3 page
		default:
			b.Mem.Write64(t+8*i, addr|leafBits(a)|descBlock)
		}
	}
	return nil
}

// Walk translates va through the tables at root like the MMU would, for
// tests and diagnostics. It returns the attribute, the level of the leaf
// (1 = 1 GB block, 2 = 2 MB block, 3 = 4 KB page) and ok=false on a fault.
func Walk(m Memory, root, va uint64) (pa uint64, a Attr, level int, ok bool) {
	return Granule4K.Walk(m, root, va)
}

// Walk is Walk for g's tables (16 KB: level 2 = 32 MB block, 3 = 16 KB page).
func (g Granule) Walk(m Memory, root, va uint64) (pa uint64, a Attr, level int, ok bool) {
	t := root
	for lvl := g.root(); lvl <= 3; lvl++ {
		shift := g.shift(lvl)
		d := m.Read64(t + 8*((va>>shift)&(g.entries()-1)))
		if d&descValid == 0 {
			return 0, 0, lvl, false
		}
		leaf := lvl == 3 || d&0b11 == descBlock
		if !leaf {
			t = d & OutputMask
			continue
		}
		size := uint64(1) << shift
		pa = d&OutputMask&^(size-1) | va&(size-1)
		switch {
		case d>>attrIdxShift&7 == mairDevice:
			a = Device
		case d>>attrIdxShift&7 == mairNormalNC:
			a = NormalNC
		case d&pxn != 0:
			a = Normal
		default:
			a = NormalExec
		}
		return pa, a, lvl, true
	}
	return 0, 0, 3, false
}

// Descriptors reads the descriptors the walk for va through 4 KB tables
// passes, from level 0 to its leaf or the first invalid one, for diagnostics.
// n is how many it read.
func Descriptors(m Memory, root, va uint64) (d [4]uint64, n int) {
	return Granule4K.Descriptors(m, root, va)
}

// Descriptors reads the descriptors the walk for va through g's tables
// passes, from g's root level to its leaf or the first invalid one, for
// diagnostics. n is how many it read.
func (g Granule) Descriptors(m Memory, root, va uint64) (d [4]uint64, n int) {
	t := root
	for lvl := g.root(); lvl <= 3; lvl++ {
		shift := g.shift(lvl)
		desc := m.Read64(t + 8*((va>>shift)&(g.entries()-1)))
		d[n] = desc
		n++
		if desc&descValid == 0 || lvl == 3 || desc&0b11 == descBlock {
			return d, n
		}
		t = desc & OutputMask
	}
	return d, n
}
