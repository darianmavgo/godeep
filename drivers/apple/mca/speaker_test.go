package mca

import "testing"

func TestJ316SpeakerWords(t *testing.T) {
	p := J316Speakers()
	if n := NSlots(p.BCLKRatio, p.SlotWidth); n != 8 {
		t.Fatalf("slots = %d, want 8", n)
	}
	mask := SlotMask(8)
	if mask != 0xff {
		t.Fatalf("mask = %#x, want 0xff", mask)
	}
	if got := CropMask(mask, p.Channels); got != 0x3f {
		t.Fatalf("crop = %#x, want 0x3f", got)
	}
	regs := SlotRegs(mask, p.Channels)
	wantRegs := [4]uint32{0xffffffff, 0xffffffc0, 0xffffffff, 0xffffff00}
	if regs != wantRegs {
		t.Fatalf("slot regs = %#x, want %#x", regs, wantRegs)
	}
	conf, err := SerdesConf(p.FE, 8, p.SlotWidth)
	if err != nil {
		t.Fatal(err)
	}
	if conf != 0x27107 {
		t.Fatalf("serdes = %#x, want 0x27107", conf)
	}
	if got := AdapterWord(p.Channels, p.SampleBits); got != 0x00404040 {
		t.Fatalf("adapter = %#x, want 0x00404040", got)
	}
	hi, lo := SyncPeriods(p.BCLKRatio)
	if hi != 127 || lo != 127 {
		t.Fatalf("sync = %d,%d, want 127,127", hi, lo)
	}
	if MCLKDiv1() != 0x100 {
		t.Fatalf("mclk = %#x, want 0x100", MCLKDiv1())
	}
	if PortClockSel(p.FE) != 0x200 || PortDataSelTXA(p.FE) != 4 || PortEnables() != 0xe {
		t.Fatalf("port clock %#x data %#x en %#x", PortClockSel(p.FE), PortDataSelTXA(p.FE), PortEnables())
	}
}
