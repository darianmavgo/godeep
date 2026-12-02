package asc_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/asc/asctest"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

func TestRTKitOverMailbox(t *testing.T) {
	const mgmt = 0
	typ := func(v uint64) uint64 { return v >> 52 & 0xff }
	model := asctest.NewModel(func(m rtkit.Message) []rtkit.Message {
		switch typ(m.Data) {
		case 2: // HELLO reply: one EPMAP page, last, no system endpoints, app EP 0x20
			return []rtkit.Message{{EP: mgmt, Data: 8<<52 | 1<<51 | 1<<32 | 1}}
		case 8: // EPMAP reply: report power on
			return []rtkit.Message{{EP: mgmt, Data: 7<<52 | rtkit.PwrOn}}
		case 0xb: // AP power state: ack
			return []rtkit.Message{{EP: mgmt, Data: m.Data}}
		}
		return nil
	})
	model.Post(rtkit.Message{EP: mgmt, Data: 1<<52 | 12<<16 | 11}) // HELLO 11..12
	mb := asc.New(model.F)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go mb.Run(ctx, nil)
	r := rtkit.New("test", mb, nil, nil)
	go r.Run(ctx)
	if err := r.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	if in := r.Info(); in.Version != 12 || in.IOP != rtkit.PwrOn || in.AP != rtkit.PwrOn {
		t.Fatalf("info %+v", in)
	}
	// the trace shows the handshake in order: HELLO in, HELLO reply out, ...
	tr := mb.Trace()
	if len(tr) < 4 || !strings.Contains(tr[0], "< ep 0x00 0x00100000000c000b") || !strings.Contains(tr[1], "> ep 0x00 0x002") {
		t.Fatalf("trace %q", tr)
	}
	if d := mb.Diag(); !strings.Contains(d, "last: +") {
		t.Fatalf("Diag without the trace: %s", d)
	}
}

func TestTraceKeepsTheLast(t *testing.T) {
	model := asctest.NewModel(func(rtkit.Message) []rtkit.Message { return nil })
	mb := asc.New(model.F)
	for i := range 40 {
		if err := mb.Send(context.Background(), rtkit.Message{EP: 0x20, Data: uint64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	tr := mb.Trace()
	if len(tr) != 16 || !strings.HasSuffix(tr[0], fmt.Sprintf("%#016x", 24)) || !strings.HasSuffix(tr[15], fmt.Sprintf("%#016x", 39)) {
		t.Fatalf("trace %q", tr)
	}
}

func TestCPU(t *testing.T) {
	f := mmio.NewFake()
	f.Set(asc.CPU_CONTROL, 0x1)
	asc.StartCPU(f)
	if !asc.CPURunning(f) || f.Get(asc.CPU_CONTROL) != 0x11 {
		t.Fatalf("asc.CPU_CONTROL %#x", f.Get(asc.CPU_CONTROL))
	}
	asc.StopCPU(f)
	if asc.CPURunning(f) {
		t.Fatal("still running")
	}
}
