package nvram

import (
	"errors"
	"fmt"

	"godeep/kernel/adt"
	"godeep/pkg/goboot/adtx"
)

// ADTLocation describes the SPI NOR controller and NVRAM partition discovered
// from Apple's live Device Tree (ADT).
type ADTLocation struct {
	SPINode *adt.Node
	SPIBase uint64
	Offset  uint32
	Size    uint32
}

// FindInADT locates the SPI NOR flash controller and its anvram partition in
// Apple's ADT. On Apple Silicon Macs (M1/M1 Pro/M2), ADT names the boot NOR
// bus /arm-io/spi1/spinor/anvram (which maps to Linux FDT spi0 @ 0x39b104000).
// We check /arm-io/spi1/spinor/anvram first, then /arm-io/spi0/spinor/anvram,
// and finally scan /arm-io for any */spinor/anvram or */nor-flash/anvram node.
func FindInADT(tree *adt.Node) (ADTLocation, error) {
	if tree == nil {
		return ADTLocation{}, errors.New("nvram: nil ADT")
	}
	var nvNode *adt.Node
	for _, p := range []string{
		"/arm-io/spi1/spinor/anvram",
		"/arm-io/spi0/spinor/anvram",
		"/arm-io/spi1/nor-flash/anvram",
		"/arm-io/spi0/nor-flash/anvram",
	} {
		if n := tree.Find(p); n != nil {
			nvNode = n
			break
		}
	}
	if nvNode == nil {
		if armIO := tree.Find("/arm-io"); armIO != nil {
			for _, bus := range armIO.Children {
				for _, child := range bus.Children {
					if child.Name == "spinor" || child.Name == "nor-flash" {
						for _, nv := range child.Children {
							if nv.Name == "anvram" {
								nvNode = nv
								break
							}
						}
					}
				}
				if nvNode != nil {
					break
				}
			}
		}
	}
	if nvNode == nil {
		return ADTLocation{}, errors.New("nvram: anvram node not found under /arm-io/spi*/spinor in ADT")
	}
	if nvNode.Parent == nil || nvNode.Parent.Parent == nil {
		return ADTLocation{}, errors.New("nvram: anvram node missing parent SPI controller in ADT")
	}
	spiNode := nvNode.Parent.Parent
	spiBase, _, err := adtx.Reg(spiNode, "reg", 0)
	if err != nil {
		return ADTLocation{}, fmt.Errorf("nvram: %s reg: %w", spiNode.Name, err)
	}
	off := uint32(DefaultNVRAMOffset)
	sz := uint32(DefaultNVRAMSize)
	if start, size, err := adtx.Reg(nvNode, "reg", 0); err == nil && size >= PartitionSize && start+size <= 0x1000000 {
		off, sz = uint32(start), uint32(size)
	}
	return ADTLocation{
		SPINode: spiNode,
		SPIBase: spiBase,
		Offset:  off,
		Size:    sz,
	}, nil
}
