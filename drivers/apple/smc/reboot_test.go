package smc

import (
	"context"
	"testing"

	"godeep/assets/dtb"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// Compile-time check: *SMC implements dev.CleanRebooter.
var _ dev.CleanRebooter = (*SMC)(nil)

func TestRebootConfigFromJ316sFDT(t *testing.T) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatalf("parse j316s DTB: %v", err)
	}
	var smcNode *fdt.Node
	root.Walk(func(n *fdt.Node) {
		if smcNode == nil && n.Compatible(Compatible) {
			smcNode = n
		}
	})
	if smcNode == nil {
		t.Fatal("no apple,t6000-smc node in j316s.dtb")
	}

	cfg, err := RebootConfigFromFDT(smcNode)
	if err != nil {
		t.Fatalf("RebootConfigFromFDT: %v", err)
	}
	if cfg.SPMI != "spmi@2920a1300" {
		t.Errorf("SPMI = %q, want spmi@2920a1300", cfg.SPMI)
	}

	want := []struct {
		name      string
		cell      NVMEMCell
		sid       byte
		addr      uint16
		bitOffset uint8
		bitLen    uint8
		fullByte  bool
	}{
		{"shutdown_flag", cfg.ShutdownFlag, 0xf, 0x600f, 3, 1, false},
		{"boot_stage", cfg.BootStage, 0xf, 0x6001, 0, 8, true},
		{"boot_error_count", cfg.BootErrorCount, 0xf, 0x6002, 0, 4, false},
		{"panic_count", cfg.PanicCount, 0xf, 0x6002, 4, 4, false},
		{"pm_setting", cfg.PMSetting, 0xf, 0x1405, 0, 8, true},
	}
	for _, tc := range want {
		if !tc.cell.Present {
			t.Errorf("%s: Present = false, want true", tc.name)
			continue
		}
		if tc.cell.SPMI != "spmi@2920a1300" {
			t.Errorf("%s: SPMI = %q, want spmi@2920a1300", tc.name, tc.cell.SPMI)
		}
		if tc.cell.SID != tc.sid || tc.cell.Addr != tc.addr ||
			tc.cell.BitOffset != tc.bitOffset || tc.cell.BitLen != tc.bitLen ||
			tc.cell.FullByte() != tc.fullByte {
			t.Errorf("%s = %+v (FullByte=%v), want sid=%#x addr=%#x bits=<%d %d> FullByte=%v",
				tc.name, tc.cell, tc.cell.FullByte(), tc.sid, tc.addr, tc.bitOffset, tc.bitLen, tc.fullByte)
		}
	}
}

func TestNVMEMCellBitfield(t *testing.T) {
	// shutdown_flag: bit 3, width 1
	sf := NVMEMCell{Addr: 0x600f, BitOffset: 3, BitLen: 1, Present: true}
	if got := sf.Extract(0xff); got != 1 {
		t.Errorf("shutdown_flag Extract(0xff) = %d, want 1", got)
	}
	if got := sf.Extract(0xf7); got != 0 {
		t.Errorf("shutdown_flag Extract(0xf7) = %d, want 0", got)
	}
	if got := sf.Insert(0xff, 0); got != 0xf7 {
		t.Errorf("shutdown_flag Insert(0xff, 0) = %#02x, want 0xf7", got)
	}
	if got := sf.Insert(0xa5, 1); got != 0xad {
		t.Errorf("shutdown_flag Insert(0xa5, 1) = %#02x, want 0xad", got)
	}

	// boot_error_count (low nibble) and panic_count (high nibble) share 0x6002
	bec := NVMEMCell{Addr: 0x6002, BitOffset: 0, BitLen: 4, Present: true}
	pc := NVMEMCell{Addr: 0x6002, BitOffset: 4, BitLen: 4, Present: true}
	if got := bec.Extract(0x25); got != 5 {
		t.Errorf("boot_error_count Extract(0x25) = %d, want 5", got)
	}
	if got := pc.Extract(0x25); got != 2 {
		t.Errorf("panic_count Extract(0x25) = %d, want 2", got)
	}
	// Clearing boot_error_count must preserve panic_count
	if got := bec.Insert(0x25, 0); got != 0x20 {
		t.Errorf("boot_error_count Insert(0x25, 0) = %#02x, want 0x20", got)
	}
	// Clearing panic_count must preserve boot_error_count
	if got := pc.Insert(0x25, 0); got != 0x05 {
		t.Errorf("panic_count Insert(0x25, 0) = %#02x, want 0x05", got)
	}

	// boot_stage: full byte
	bs := NVMEMCell{Addr: 0x6001, BitOffset: 0, BitLen: 8, Present: true}
	if got := bs.Insert(0x2f, BootStageKernelStarted); got != 0x30 {
		t.Errorf("boot_stage Insert(0x2f, 0x30) = %#02x, want 0x30", got)
	}
	if got := bs.Insert(0x30, BootStageShutdown); got != 0x00 {
		t.Errorf("boot_stage Insert(0x30, 0x00) = %#02x, want 0x00", got)
	}
}

func TestRebootSMCKeys(t *testing.T) {
	cases := []struct {
		s    string
		want uint32
	}{
		{MBSEKey, 0x4d425345},
		{MBSERestartWarn, 0x72657374},
		{MBSERestart, 0x70687261},
		{MBSEPowerOffW, 0x6f666677},
		{MBSEPowerOff, 0x6f666631},
	}
	for _, tc := range cases {
		if got := Key(tc.s); got != tc.want {
			t.Errorf("Key(%q) = %#08x, want %#08x", tc.s, got, tc.want)
		}
		if got := keyName(tc.want); got != tc.s {
			t.Errorf("keyName(%#08x) = %q, want %q", tc.want, got, tc.s)
		}
	}
}

func TestDecodeEventRealM1ProPayloads(t *testing.T) {
	// Hex payloads captured on the M1 Pro MacBook Pro (J316sAP) in
	// testdata/linuxref/20261202-172928-trace-power-button and
	// testdata/linuxref/20261202-172857-trace-lid.
	cases := []struct {
		name    string
		raw     uint32
		kind    EventKind
		pressed bool
	}{
		{"touchid power press (real trace)", 0x72010601, EventPowerButton, true},
		{"touchid power release (real trace)", 0x72010600, EventPowerButton, false},
		{"power button 0x01 press", 0x72010101, EventPowerButton, true},
		{"power button 0x01 release", 0x72010100, EventPowerButton, false},
		{"legacy 0x7101 power press", 0x71010001, EventPowerButton, true},
		{"legacy 0x7101 power release", 0x71010000, EventPowerButton, false},
		{"unknown 0x7201 button", 0x72019901, EventOther, false},
		{"lid closed (real trace 03 01 00)", 0x72030100, EventLid, true},
		{"lid opened (real trace 03 00 01)", 0x72030001, EventLid, false},
		{"unrelated notification", 0x70000001, EventOther, false},
	}
	for _, tc := range cases {
		ev := DecodeEvent(tc.raw)
		if ev.Kind != tc.kind || ev.Pressed != tc.pressed || ev.Raw != tc.raw {
			t.Errorf("%s (%#08x): got %+v, want Kind=%v Pressed=%v", tc.name, tc.raw, ev, tc.kind, tc.pressed)
		}
	}
}

func TestSubscribeEventsAndImmediateLidUpdate(t *testing.T) {
	s := &SMC{events: make(chan Event, 8)}
	s.notePower(100, 1, 0, true, true, true)

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	ctx2, cancel2 := context.WithCancel(context.Background())

	ch1 := s.SubscribeEvents(ctx1)
	ch2 := s.SubscribeEvents(ctx2)

	// Lid close notification updates PowerStatus immediately and fans out to both subscribers.
	s.recordNotify(0x72030100)
	_, _, lidClosed, ok := s.PowerStatus()
	if !ok || !lidClosed {
		t.Fatalf("after 0x72030100: PowerStatus ok=%v lidClosed=%v, want true/true", ok, lidClosed)
	}
	for i, ch := range []<-chan Event{ch1, ch2} {
		select {
		case ev := <-ch:
			if ev.Kind != EventLid || !ev.Pressed {
				t.Fatalf("sub %d: got %+v, want EventLid Pressed=true", i, ev)
			}
		default:
			t.Fatalf("sub %d did not receive lid close event", i)
		}
	}

	// Canceling subscriber 2 removes it while subscriber 1 still receives lid open.
	cancel2()
	s.recordNotify(0x72030001)
	_, _, lidClosed, ok = s.PowerStatus()
	if !ok || lidClosed {
		t.Fatalf("after 0x72030001: PowerStatus ok=%v lidClosed=%v, want true/false", ok, lidClosed)
	}
	select {
	case ev := <-ch1:
		if ev.Kind != EventLid || ev.Pressed {
			t.Fatalf("sub 1: got %+v, want EventLid Pressed=false", ev)
		}
	default:
		t.Fatal("sub 1 did not receive lid open event")
	}
	select {
	case ev := <-ch2:
		t.Fatalf("canceled sub 2 unexpectedly received %+v", ev)
	default:
	}
}

func TestLidEventBeforeBUIC(t *testing.T) {
	s := &SMC{events: make(chan Event, 4)}
	if _, _, _, ok := s.PowerStatus(); ok {
		t.Fatal("expected ok=false before any battery or lid reading")
	}
	s.recordNotify(0x72030100)
	pct, _, lidClosed, ok := s.PowerStatus()
	if !ok || !lidClosed || pct != 0 {
		t.Fatalf("after lid close before BUIC: ok=%v lidClosed=%v pct=%d, want true/true/0", ok, lidClosed, pct)
	}
}
