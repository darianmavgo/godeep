package dcp

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"godeep/drivers/apple/asc/asctest"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
	"godeep/kernel/rtkit"
	"godeep/pkg/ca"
	"godeep/pkg/compositor"
)

type fakeMailbox struct {
	sent chan rtkit.Message
	recv chan rtkit.Message
}

func newFakeMailbox() *fakeMailbox {
	return &fakeMailbox{
		sent: make(chan rtkit.Message, 8),
		recv: make(chan rtkit.Message, 8),
	}
}

func (f *fakeMailbox) Send(ctx context.Context, m rtkit.Message) error {
	select {
	case f.sent <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeMailbox) Recv() <-chan rtkit.Message { return f.recv }

func TestDCPAtomicSwapAndVsync(t *testing.T) {
	mem := make([]byte, 2*1024*1024)
	pool := dma.New(dma.Region{Base: 0x10000000, Mem: mem})
	mbox := newFakeMailbox()

	drv, err := New(Config{
		Mode:      image.Pt(128, 128),
		MaxPlanes: 2,
	}, mbox, pool, nil)
	if err != nil {
		t.Fatalf("dcp.New: %v", err)
	}
	defer drv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Run DCP's mailbox receive loop.
	go func() { _ = drv.Run(ctx) }()

	// Simulate DCP firmware acknowledging every swap_submit with swap_complete.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-mbox.sent:
				seq := m.Data & msgIDMask
				mbox.recv <- rtkit.Message{
					EP:   m.EP,
					Data: msgSwapComplete | seq,
				}
			}
		}
	}()

	// Build a 2-layer Core Animation tree: background + promoted DMA cursor.
	curBuf, err := pool.AllocPixelBuffer(16, 16, dma.FormatARGB8888)
	if err != nil {
		t.Fatal(err)
	}
	defer curBuf.Free()
	curBuf.Fill(color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})

	root := ca.NewLayer("root", image.Rect(0, 0, 128, 128))
	root.Color = color.RGBA{R: 0x1a, G: 0x1b, B: 0x26, A: 0xff}
	cursor := ca.NewLayer("cursor", image.Rect(0, 0, 16, 16))
	cursor.Promotable = true
	cursor.Backing = curBuf
	cursor.PosX, cursor.PosY = 32, 48

	tree := ca.NewTree(root)
	tree.Commit(func(r *ca.Layer) { r.AddSublayer(cursor) })
	snap, _ := tree.Snapshot(time.Now())

	comp := compositor.New(drv, pool)
	defer comp.Close()

	stats, err := comp.Compose(ctx, snap)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if stats.PromotedPlanes != 1 || stats.TotalPlanes != 2 {
		t.Fatalf("stats = %+v, want Promoted=1 Total=2", stats)
	}

	// Verify the shared DMA swap buffer contains 2 encoded planes.
	if got := binary.LittleEndian.Uint32(drv.swapBuf.Bytes[0:4]); got != 2 {
		t.Errorf("encoded plane count = %d, want 2", got)
	}

	// Verify swap-complete triggered a Vsync tick for DisplayLink.
	select {
	case <-drv.Vsync():
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for DCP Vsync tick")
	}
}

func TestDCPDriverAndFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("dcp@231c00000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x231c00000, Size: 0x4000})
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ConfigFromFDT(root.Find("/dcp@231c00000"), image.Pt(1920, 1080))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CPU != 0x231c00000 || cfg.Mailbox != 0x231c08000 || cfg.Mode.X != 1920 {
		t.Fatalf("ConfigFromFDT = %+v", cfg)
	}

	cpuFake := mmio.NewFake()
	model := asctest.NewModel(func(m rtkit.Message) []rtkit.Message {
		if m.EP == 0 {
			switch m.Data >> 52 & 0xff {
			case 6:
				return []rtkit.Message{{EP: 0, Data: 1<<52 | 12<<16 | 12}}
			case 2:
				return []rtkit.Message{{EP: 0, Data: 8<<52 | 1<<51 | (1 << (DefaultDisplayEP - 0x20)) | 1<<32}}
			case 8:
				return []rtkit.Message{{EP: 0, Data: 7<<52 | rtkit.PwrOn}}
			case 0xb:
				return []rtkit.Message{{EP: 0, Data: m.Data}}
			}
			return nil
		}
		if m.EP == DefaultDisplayEP && (m.Data&msgTagMask) == msgSwapSubmit {
			seq := m.Data & msgIDMask
			return []rtkit.Message{{EP: DefaultDisplayEP, Data: msgSwapComplete | seq}}
		}
		return nil
	})
	regs := func(base uint64) mmio.Regs64 {
		if base == cfg.Mailbox {
			return model.F
		}
		return cpuFake
	}
	for _, d := range Drivers(regs) {
		dev.Register(d)
	}
	mem := make([]byte, 2<<20)
	pool := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})
	mgr := dev.NewManager(proc.NewTable(), nil, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mgr.Start(ctx, []dev.Node{{Name: "dcp0", Compatible: Compatible, Config: cfg}})
	svc, err := mgr.Get(ctx, "dcp0")
	if err != nil {
		t.Fatal(err)
	}
	drv := svc.(*DCP)
	if err := drv.Submit(ctx, compositor.Frame{}); err != nil {
		t.Fatal(err)
	}
	if d := drv.Devices()[0]; !strings.Contains(d, "1920x1080") || !strings.Contains(d, "swaps 1") {
		t.Fatalf("Devices = %q", d)
	}
}
