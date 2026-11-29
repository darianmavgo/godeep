//go:build godeep && arm64 && applem1

package applem1

import (
	"image"

	"godeep/drivers/apple/dcp"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// NewDCP creates a bare-metal Apple Silicon DCP DisplayBackend wired to the
// board's DART IOMMU and RTKit mailbox.
func NewDCP(mode image.Point, mbox rtkit.Mailbox, pool *dma.Allocator, dmaReg *dma.Region, dartBase uint64, dartStream int) (*dcp.DCP, error) {
	var dartRegs mmio.Regs
	if dartBase != 0 {
		dartRegs = mmio.Window{Base: dartBase}
	}
	return dcp.New(dcp.Config{
		Mode:       mode,
		MaxPlanes:  dcp.DefaultMaxPlanes,
		DisplayEP:  dcp.DefaultDisplayEP,
		DARTRegs:   dartRegs,
		DARTStream: dartStream,
		DARTBus:    0x2000_0000,
	}, mbox, pool, dmaReg)
}
