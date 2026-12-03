package dart

import (
	"fmt"

	"godeep/kernel/fdt"
)

// Region is memory a coprocessor's firmware expects at a fixed bus
// address: iBoot put the firmware (or its data, or the framebuffer) there,
// and m1n1 records where in the device tree.
type Region struct {
	Phys, Bus, Size uint64
}

// Stream is one DART in front of a device, and the device's stream on it.
type Stream struct {
	Base   uint64
	Stream int
}

// Streams reads n's iommus: every DART (a device may sit behind several:
// SIO two, ISP three) with its stream.
func Streams(n *fdt.Node) []Stream {
	refs, err := n.Refs("iommus", "#iommu-cells")
	if err != nil {
		return nil
	}
	var out []Stream
	for _, r := range refs {
		reg := r.Node.Reg()
		if len(reg) == 0 {
			continue
		}
		s := Stream{Base: reg[0].Base}
		if len(r.Args) > 0 {
			s.Stream = int(r.Args[0])
		}
		out = append(out, s)
	}
	return out
}

// FixedRegions reads n's memory-region list: each region's physical range
// and the bus address its iommu-addresses give it for n (entries of
// <phandle addr-hi addr-lo size-hi size-lo>). A region with no entry for n
// is skipped: it isn't mapped through n's DART.
func FixedRegions(n *fdt.Node) ([]Region, error) {
	self := n.Phandle()
	var out []Region
	for _, h := range n.U32s("memory-region") {
		m := n.ByPhandle(h)
		if m == nil {
			return nil, fmt.Errorf("dart: %s: memory-region %#x: no such node", n.Path, h)
		}
		reg := m.Reg()
		ia := m.U32s("iommu-addresses")
		for i := 0; i+5 <= len(ia); i += 5 {
			if ia[i] != self {
				continue
			}
			if len(reg) == 0 {
				return nil, fmt.Errorf("dart: %s has no reg", m.Path)
			}
			bus := uint64(ia[i+1])<<32 | uint64(ia[i+2])
			size := uint64(ia[i+3])<<32 | uint64(ia[i+4])
			if size != reg[0].Size {
				return nil, fmt.Errorf("dart: %s: iommu-addresses size %#x, reg size %#x", m.Path, size, reg[0].Size)
			}
			out = append(out, Region{Phys: reg[0].Base, Bus: bus, Size: size})
		}
	}
	return out, nil
}

// MapRegions adds every region to t at its bus address.
func (t *Tables) MapRegions(rs []Region) error {
	for _, r := range rs {
		if err := t.Map(r.Phys, int(r.Size), r.Bus); err != nil {
			return fmt.Errorf("fixed region %#x+%#x at bus %#x: %w", r.Phys, r.Size, r.Bus, err)
		}
	}
	return nil
}
