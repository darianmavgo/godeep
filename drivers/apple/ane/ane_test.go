package ane

import (
	"context"
	"strings"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

func TestANEExecute(t *testing.T) {
	f := mmio.NewFake()
	f.OnWrite = func(f *mmio.Fake, off uint64, v uint32) bool {
		if off == REG_TQ_PUSH && v == 1 {
			f.Set(REG_TQ_CYCLES, 12500)
			f.Set(REG_TQ_STATUS, TQ_STATUS_DONE)
			return true
		}
		if off == REG_TQ_STATUS {
			f.Set(REG_TQ_STATUS, f.Get(REG_TQ_STATUS)&^v)
			return true
		}
		return false
	}
	for _, d := range Drivers(func(uint64) mmio.Regs { return f }) {
		dev.Register(d)
	}
	mem := make([]byte, 1<<18)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})
	inBuf, _ := alloc.Alloc(1024, 64)
	outBuf, _ := alloc.Alloc(1024, 64)
	defer inBuf.Free()
	defer outBuf.Free()

	mgr := dev.NewManager(proc.NewTable(), nil, alloc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{{
		Name:       "ane0",
		Compatible: Compatible,
		Reg:        []dev.Range{{Base: 0x2_6c00_0000, Size: 0x4000}},
	}})
	svc, err := mgr.Get(ctx, "ane0")
	if err != nil {
		t.Fatal(err)
	}
	eng := svc.(*Engine)
	res, err := eng.Execute(ctx, Program{ProcedureID: 1, Tiles: 16, Input: inBuf, Output: outBuf})
	if err != nil || res.Cycles != 12500 {
		t.Fatalf("Execute = %+v, %v", res, err)
	}
	if d := eng.Devices()[0]; !strings.Contains(d, "16-core TQ") || !strings.Contains(d, "runs 1") {
		t.Fatalf("Devices = %q", d)
	}
}
