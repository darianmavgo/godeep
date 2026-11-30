package sio

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/asc/asctest"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/rtkit"
)

func TestSIOChannelLifecycle(t *testing.T) {
	var mu sync.Mutex
	params := map[uint16]uint32{uint16(ParamNChan): 32}
	var lastIssued uint32
	var terminated bool

	var model *asctest.Model
	model = asctest.NewModel(func(m rtkit.Message) []rtkit.Message {
		if m.EP == 0 {
			switch m.Data >> 52 & 0xff {
			case 6: // Wake -> HELLO
				return []rtkit.Message{{EP: 0, Data: 1<<52 | 12<<16 | 12}}
			case 2: // HELLO_ACK -> EP map (EP 0x20)
				return []rtkit.Message{{EP: 0, Data: 8<<52 | 1<<51 | 1<<32 | 1}}
			case 8: // StartEP -> IOP power on
				return []rtkit.Message{{EP: 0, Data: 7<<52 | rtkit.PwrOn}}
			case 0xb:
				return []rtkit.Message{{EP: 0, Data: m.Data}}
			}
			return nil
		}
		typ, ch, tag, param, data := UnpackMsg(m.Data)
		mu.Lock()
		defer mu.Unlock()
		switch typ {
		case MsgStart, MsgSetup, MsgConfigure:
			return []rtkit.Message{{EP: Endpoint, Data: PackMsg(MsgAck, ch, tag, 0, 0)}}
		case MsgGetParam:
			v := params[uint16(ch)<<8|uint16(param)]
			return []rtkit.Message{{EP: Endpoint, Data: PackMsg(MsgAck, ch, tag, param, v)}}
		case MsgSetParam:
			params[uint16(ch)<<8|uint16(param)] = data
			return []rtkit.Message{{EP: Endpoint, Data: PackMsg(MsgAck, ch, tag, param, 0)}}
		case MsgIssue:
			lastIssued = data
			return []rtkit.Message{
				{EP: Endpoint, Data: PackMsg(MsgAck, ch, tag, 0, 0)},
				{EP: Endpoint, Data: PackMsg(MsgComplete, ch, tag, 0, 512)},
			}
		case MsgTerminate:
			terminated = true
			return []rtkit.Message{{EP: Endpoint, Data: PackMsg(MsgAck, ch, tag, 0, 0)}}
		}
		return []rtkit.Message{{EP: Endpoint, Data: PackMsg(MsgNack, ch, tag, 0, 1)}}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mem := make([]byte, 1<<18)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})

	mb := asc.New(model.F)
	go mb.Run(ctx, nil)
	rk := rtkit.New("sio", mb, alloc, nil)
	go rk.Run(ctx)

	s, err := Start(ctx, rk, alloc)
	if err != nil {
		t.Fatal(err)
	}
	s.pumping.Store(true)
	go s.Pump(ctx)

	if s.Channels() != 32 {
		t.Fatalf("Channels = %d, want 32", s.Channels())
	}

	compCh, err := s.OpenChannel(ctx, 4, ChannelConfig{FIFO: 0x2000, Timeout: 100, Limit: 8, Depth: 16})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := alloc.Alloc(512, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer payload.Free()

	desc, err := s.Issue(ctx, 4, payload, 512)
	if err != nil {
		t.Fatal(err)
	}
	defer desc.Free()

	comp := <-compCh
	if comp.Err != nil || comp.Channel != 4 || comp.Bytes != 512 {
		t.Fatalf("completion = %+v", comp)
	}

	mu.Lock()
	if lastIssued != uint32(desc.Bus) {
		t.Fatalf("lastIssued = %#x, want %#x", lastIssued, desc.Bus)
	}
	mu.Unlock()

	if err := s.Terminate(ctx, 4); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if !terminated {
		t.Fatal("Terminate not received")
	}
	mu.Unlock()

	if d := s.Devices()[0]; !strings.Contains(d, "32 DMA channels") || !strings.Contains(d, "completed 1") {
		t.Fatalf("Devices = %q", d)
	}
}

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("iommu@39b004000")
	b.PropU32("phandle", 10)
	b.PropU32("#iommu-cells", 1)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b004000, Size: 0x4000})
	b.End()
	b.Begin("mbox@39bc08000")
	b.PropU32("phandle", 11)
	b.PropU32("#mbox-cells", 0)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39bc08000, Size: 0x4000})
	b.End()
	b.Begin("sio@39bc00000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39bc00000, Size: 0x4000})
	b.PropU32("mboxes", 11)
	b.PropU32("iommus", 10, 2)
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
	c, err := ConfigFromFDT(root.Find("/sio@39bc00000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.CPU != 0x39bc00000 || c.Mailbox != 0x39bc08000 || c.DART != 0x39b004000 || c.DARTStream != 2 {
		t.Fatalf("Config = %+v", c)
	}
}
