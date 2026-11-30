package admac

import (
	"context"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

type fakeADMAC struct {
	mu      sync.Mutex
	f       *mmio.Fake
	txEn    uint32
	rxEn    uint32
	descW   map[int][]uint32
	reports map[int][]uint32
}

func newFakeADMAC() *fakeADMAC {
	m := &fakeADMAC{
		f:       mmio.NewFake(),
		descW:   map[int][]uint32{},
		reports: map[int][]uint32{},
	}
	m.f.OnWrite = func(f *mmio.Fake, off uint64, v uint32) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch off {
		case REG_TX_EN:
			m.txEn |= v
			return true
		case REG_TX_EN_CLR:
			m.txEn &^= v
			return true
		case REG_RX_EN:
			m.rxEn |= v
			return true
		case REG_RX_EN_CLR:
			m.rxEn &^= v
			return true
		}
		if off >= CHAN_BASE {
			ch := int((off - CHAN_BASE) / CHAN_STRIDE)
			reg := (off - CHAN_BASE) % CHAN_STRIDE
			if reg == REG_DESC_WRITE {
				m.descW[ch] = append(m.descW[ch], v)
				if len(m.descW[ch])%4 == 0 {
					n := len(m.descW[ch])
					length := m.descW[ch][n-2]
					flags := m.descW[ch][n-1]
					m.reports[ch] = append(m.reports[ch], length, 0, 0, flags)
				}
				return true
			}
		}
		return false
	}
	m.f.OnRead = func(f *mmio.Fake, off uint64) (uint32, bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if off >= CHAN_BASE {
			ch := int((off - CHAN_BASE) / CHAN_STRIDE)
			reg := (off - CHAN_BASE) % CHAN_STRIDE
			switch reg {
			case REG_DESC_RING:
				return 0, true
			case REG_REPORT_RING:
				if len(m.reports[ch]) == 0 {
					return RING_EMPTY, true
				}
				return 0, true
			case REG_REPORT_READ:
				q := m.reports[ch]
				if len(q) == 0 {
					return 0, true
				}
				v := q[0]
				m.reports[ch] = q[1:]
				return v, true
			}
		}
		return 0, false
	}
	return m
}

func TestADMACLifecycle(t *testing.T) {
	hw := newFakeADMAC()
	for _, d := range Drivers(func(uint64) mmio.Regs { return hw.f }) {
		dev.Register(d)
	}
	mem := make([]byte, 1<<18)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})
	mgr := dev.NewManager(proc.NewTable(), nil, alloc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mgr.Start(ctx, []dev.Node{{
		Name:       "admac0",
		Compatible: Compatible,
		Reg:        []dev.Range{{Base: 0x2_9b40_0000, Size: 0x34000}},
		Config:     Config{NChannels: 24},
	}})
	svc, err := mgr.Get(ctx, "admac0")
	if err != nil {
		t.Fatal(err)
	}
	ctl := svc.(*Controller)

	if err := ctl.ResetChannel(0); err != nil {
		t.Fatal(err)
	}
	if err := ctl.ConfigureBus(0, 32, 2); err != nil {
		t.Fatal(err)
	}
	if err := ctl.Submit(0, 0x1000_4000, 4096, 7, true); err != nil {
		t.Fatal(err)
	}
	if err := ctl.Start(0); err != nil {
		t.Fatal(err)
	}
	if err := ctl.Start(3); err != nil {
		t.Fatal(err)
	}
	hw.mu.Lock()
	if hw.txEn != 1<<0 || hw.rxEn != 1<<1 {
		t.Fatalf("txEn=%#x rxEn=%#x", hw.txEn, hw.rxEn)
	}
	hw.mu.Unlock()

	rep, ok, err := ctl.PollReport(0)
	if err != nil || !ok || rep.Count != 4096 || rep.ID != 7 {
		t.Fatalf("PollReport = %+v, %v, %v", rep, ok, err)
	}
	if _, ok, err := ctl.PollReport(0); err != nil || ok {
		t.Fatalf("expected empty report ring, got ok=%v err=%v", ok, err)
	}
	if err := ctl.Stop(0); err != nil {
		t.Fatal(err)
	}
	if d := ctl.Devices()[0]; !strings.Contains(d, "submits 1, reports 1") {
		t.Fatalf("Devices = %q", d)
	}
}

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("admac@29b400000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x29b400000, Size: 0x34000})
	b.PropU32("apple,nchannels", 16)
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
	cfg, err := ConfigFromFDT(root.Find("/admac@29b400000"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NChannels != 16 {
		t.Fatalf("NChannels = %d, want 16", cfg.NChannels)
	}
}
