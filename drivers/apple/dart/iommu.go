package dart

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"godeep/kernel/dma"
	"godeep/kernel/mmio"
)

// IOMMU implements dma.IOMMU with dynamic per-buffer 16 KB page-table mappings
// and DART TLB invalidation for a single DART stream.
type IOMMU struct {
	mu      sync.Mutex
	r       mmio.Regs
	stream  int
	alloc   *dma.Allocator
	busBase uint64
	busEnd  uint64
	nextBus uint64

	l1     *dma.Buffer
	l2     map[uint64]*dma.Buffer
	mapped map[uint64]int // iova -> page count
	free   []iovaSpan     // recycled IOVA spans
}

type iovaSpan struct {
	base  uint64
	pages int
}

var _ dma.IOMMU = (*IOMMU)(nil)

// NewIOMMU allocates an L1 table, attaches it to stream on DART r, and returns
// a dma.IOMMU that dynamically maps individual buffers in [busBase, busBase+busSize).
func NewIOMMU(r mmio.Regs, stream int, alloc *dma.Allocator, busBase, busSize uint64) (*IOMMU, error) {
	if alloc == nil {
		return nil, errors.New("dart: nil DMA allocator")
	}
	if busBase%PageSize != 0 || busSize%PageSize != 0 || busSize == 0 || busBase+busSize > ttbrSpan {
		return nil, fmt.Errorf("dart: invalid IOVA range %#x+%#x", busBase, busSize)
	}
	l1, err := alloc.Alloc(PageSize, PageSize)
	if err != nil {
		return nil, err
	}
	tb := &Tables{Bus: busBase, Size: int(busSize), l1: l1}
	if err := Attach(r, stream, tb); err != nil {
		l1.Free()
		return nil, err
	}
	return &IOMMU{
		r:       r,
		stream:  stream,
		alloc:   alloc,
		busBase: busBase,
		busEnd:  busBase + busSize,
		nextBus: busBase,
		l1:      l1,
		l2:      make(map[uint64]*dma.Buffer),
		mapped:  make(map[uint64]int),
	}, nil
}

// Map maps b into the stream's IOVA space at 16 KB granularity and invalidates
// the DART TLB. Returns the IOVA (preserving any sub-page offset in b.Phys).
func (m *IOMMU) Map(b *dma.Buffer, _ dma.Direction) (uint64, error) {
	if b == nil || len(b.Bytes) == 0 {
		return 0, errors.New("dart: empty buffer")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.l1 == nil {
		return 0, errors.New("dart: IOMMU closed")
	}
	pageOff := b.Phys & (PageSize - 1)
	physBase := b.Phys &^ (PageSize - 1)
	span := int(pageOff) + len(b.Bytes)
	pages := (span + PageSize - 1) / PageSize

	base, err := m.allocIOVALocked(pages)
	if err != nil {
		return 0, err
	}
	for i := 0; i < pages; i++ {
		iova := base + uint64(i)*PageSize
		i1, i2 := iova>>25&(entries-1), iova>>14&(entries-1)
		l2 := m.l2[i1]
		if l2 == nil {
			l2, err = m.alloc.Alloc(PageSize, PageSize)
			if err != nil {
				m.clearPagesLocked(base, i)
				m.freeIOVALocked(base, pages)
				return 0, err
			}
			m.l2[i1] = l2
			binary.LittleEndian.PutUint64(m.l1.Bytes[8*i1:], pte(l2.Phys)|PTE_VALID)
		}
		pa := physBase + uint64(i)*PageSize
		binary.LittleEndian.PutUint64(l2.Bytes[8*i2:], pte(pa)|pteSubpageEnd|PTE_VALID)
	}
	if err := Invalidate(m.r, m.stream); err != nil {
		m.clearPagesLocked(base, pages)
		m.freeIOVALocked(base, pages)
		return 0, err
	}
	m.mapped[base] = pages
	return base + pageOff, nil
}

// Unmap clears the PTEs for iova, invalidates the DART TLB, and recycles the
// IOVA range for future Map calls.
func (m *IOMMU) Unmap(iova uint64, _ int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.l1 == nil {
		return errors.New("dart: IOMMU closed")
	}
	base := iova &^ (PageSize - 1)
	pages, ok := m.mapped[base]
	if !ok {
		return fmt.Errorf("dart: IOVA %#x not mapped", iova)
	}
	delete(m.mapped, base)
	m.clearPagesLocked(base, pages)
	err := Invalidate(m.r, m.stream)
	m.freeIOVALocked(base, pages)
	return err
}

// Close disables translation on the stream and frees all page-table buffers.
func (m *IOMMU) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.l1 == nil {
		return
	}
	m.r.Write32(TCR0+4*uint64(m.stream), 0)
	_ = Invalidate(m.r, m.stream)
	for _, b := range m.l2 {
		b.Free()
	}
	m.l2 = nil
	m.l1.Free()
	m.l1 = nil
	m.mapped = nil
	m.free = nil
}

func (m *IOMMU) allocIOVALocked(pages int) (uint64, error) {
	for i, sp := range m.free {
		if sp.pages >= pages {
			base := sp.base
			if sp.pages == pages {
				m.free = append(m.free[:i], m.free[i+1:]...)
			} else {
				m.free[i] = iovaSpan{base: sp.base + uint64(pages)*PageSize, pages: sp.pages - pages}
			}
			return base, nil
		}
	}
	need := uint64(pages) * PageSize
	if m.nextBus+need > m.busEnd {
		return 0, errors.New("dart: out of IOVA space")
	}
	base := m.nextBus
	m.nextBus += need
	return base, nil
}

func (m *IOMMU) freeIOVALocked(base uint64, pages int) {
	m.free = append(m.free, iovaSpan{base: base, pages: pages})
}

func (m *IOMMU) clearPagesLocked(base uint64, pages int) {
	for i := 0; i < pages; i++ {
		iova := base + uint64(i)*PageSize
		i1, i2 := iova>>25&(entries-1), iova>>14&(entries-1)
		if l2 := m.l2[i1]; l2 != nil {
			binary.LittleEndian.PutUint64(l2.Bytes[8*i2:], 0)
		}
	}
}
