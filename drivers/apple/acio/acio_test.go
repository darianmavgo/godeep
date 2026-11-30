package acio

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

func TestACIOControlChannel(t *testing.T) {
	f := mmio.NewFake()
	f.Set(REG_HOP_COUNT, 16)
	mem := make([]byte, 1<<20)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})

	for _, d := range Drivers(func(uint64) mmio.Regs { return f }) {
		dev.Register(d)
	}
	mgr := dev.NewManager(proc.NewTable(), nil, alloc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{{
		Name:       "acio0",
		Compatible: Compatible,
		Reg:        []dev.Range{{Base: 0x5_0000_0000, Size: 0x40000}},
	}})
	svc, err := mgr.Get(ctx, "acio0")
	if err != nil {
		t.Fatal(err)
	}
	rt := svc.(*Router)

	if f.Get(REG_TX_OPTIONS_BASE) != RING_FLAG_VALID|RING_FLAG_RAW {
		t.Fatal("TX Ring 0 not enabled")
	}
	if err := rt.SendControl(ControlPacket{PDF: PDFReadReq, Payload: []byte{1, 2, 3, 4}}); err != nil {
		t.Fatal(err)
	}
	if prod := f.Get(REG_TX_RING_BASE+8) >> 16; prod != 1 {
		t.Fatalf("TX producer = %d, want 1", prod)
	}

	// Simulate an inbound USB4 hot-plug notification on RX Ring 0 slot 0.
	copy(rt.rxBuf.Bytes[0:], []byte{0xaa, 0xbb, 0xcc})
	rt.rxDesc.Store32(8, DESC_DONE|uint32(PDFHotPlug)<<16|3)

	pkt, ok := rt.PollControl()
	if !ok || pkt.PDF != PDFHotPlug || !bytes.Equal(pkt.Payload, []byte{0xaa, 0xbb, 0xcc}) {
		t.Fatalf("PollControl = %+v, %v", pkt, ok)
	}
	if d := rt.Devices()[0]; !strings.Contains(d, "16 hops") || !strings.Contains(d, "tx 1 pkts, rx 1 pkts") {
		t.Fatalf("Devices = %q", d)
	}
}
