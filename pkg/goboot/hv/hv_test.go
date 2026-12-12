package hv

import (
	"encoding/binary"
	"testing"
)

func newTable(t *testing.T, bits int) *Table {
	tb, err := New(make([]byte, 64*tableLen), 0x10290000000, bits)
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestStage2(t *testing.T) {
	for _, bits := range []int{36, 42} {
		tb := newTable(t, bits)
		// 64 MB of RAM identity-mapped (two L2 blocks), a 16 KB MMIO page
		// hooked inside a mapped 32 MB block (forcing a split), a traced
		// page and a read-only page.
		ram := uint64(0x8_0000_0000) & (1<<bits - 1)
		if err := tb.Map(ram, ram, 64<<20); err != nil {
			t.Fatal(err)
		}
		if err := tb.Hook(ram+0x4000, PageSize, SpteHook, 7); err != nil {
			t.Fatal(err)
		}
		if err := tb.Trace(ram+0x8000, 0x2_3b70_0000, PageSize, SpteTraceRead|SpteTraceWrite); err != nil {
			t.Fatal(err)
		}
		if err := tb.MapRO(ram+0xc000, ram+0xc000, PageSize); err != nil {
			t.Fatal(err)
		}
		e, ok := tb.Lookup(ram + 0x123)
		if !ok || !e.Mapped || e.PA != ram+0x123 {
			t.Fatalf("%d bits: first page %+v", bits, e)
		}
		if e, _ := tb.Lookup(ram + 0x4010); e.Mapped || e.Kind != SpteHook || e.ID != 7 {
			t.Fatalf("hook %+v", e)
		}
		if e, _ := tb.Lookup(ram + 0x8004); e.Mapped || e.Kind != SpteMap || e.PA != 0x2_3b70_0004 || e.Trace == 0 {
			t.Fatalf("trace %+v", e)
		}
		if e, _ := tb.Lookup(ram + 0xc000); !e.Mapped || !e.ReadOnly {
			t.Fatalf("ro %+v", e)
		}
		// The rest of the split block still maps through, and so does the
		// second block.
		if e, _ := tb.Lookup(ram + 0x1ff_c000); !e.Mapped || e.PA != ram+0x1ff_c000 {
			t.Fatalf("split block tail %+v", e)
		}
		if e, _ := tb.Lookup(ram + 0x300_0000); !e.Mapped || e.PA != ram+0x300_0000 {
			t.Fatalf("second block %+v", e)
		}
		if _, ok := tb.Lookup(ram + 0x400_0000); ok {
			t.Fatal("unmapped IPA found")
		}
	}
}

func TestStage2Rejects(t *testing.T) {
	tb := newTable(t, 36)
	if tb.Map(0x1000, 0, PageSize) == nil || tb.Map(1<<36, 0, PageSize) == nil || tb.Hook(0, PageSize, 9, 0) == nil {
		t.Fatal("bad mapping accepted")
	}
	if tb.Trace(0, 0, PageSize, 0) == nil {
		t.Fatal("trace without flags accepted")
	}
	if v := tb.VTCR(3); v&0x3f != 28 || v>>14&3 != 2 || v>>6&3 != 1 {
		t.Fatalf("VTCR %#x", v)
	}
}

func insn(b ...byte) uint32 { return binary.LittleEndian.Uint32(b) }

func TestDecode(t *testing.T) {
	cases := []struct {
		name string
		in   uint32
		want Access
	}{
		{"ldr w1, [x2, #8]", insn(0x41, 0x08, 0x40, 0xb9), Access{Width: 2, Rt: 1, Rn: 2}},
		{"ldr x3, [x4], #16", insn(0x83, 0x04, 0x41, 0xf8), Access{Width: 3, Rt: 3, Rn: 4, Writeback: 16}},
		{"str w5, [x6, #-4]!", insn(0xc5, 0xcc, 0x1f, 0xb8), Access{Write: true, Width: 2, Rt: 5, Rn: 6, Writeback: -4}},
		{"ldrsh x7, [x8, #2]", insn(0x07, 0x05, 0x80, 0x79), Access{Width: 1, Rt: 7, Rn: 8, Signed: true, SF: true}},
		{"ldrsb w9, [x10]", insn(0x49, 0x01, 0xc0, 0x39), Access{Width: 0, Rt: 9, Rn: 10, Signed: true}},
		{"str x11, [x12, x13]", insn(0x8b, 0x69, 0x2d, 0xf8), Access{Write: true, Width: 3, Rt: 11, Rn: 12}},
		{"ldp w14, w15, [x16, #8]", insn(0x0e, 0x3e, 0x41, 0x29), Access{Width: 2, Rt: 14, Rn: 16, Pair: true, Rt2: 15}},
		{"stp x17, x18, [x19], #16", insn(0x71, 0x4a, 0x81, 0xa8), Access{Write: true, Width: 3, Rt: 17, Rn: 19, Pair: true, Rt2: 18, Writeback: 16}},
		{"ldur w20, [x21, #-3]", insn(0xb4, 0xd2, 0x5f, 0xb8), Access{Width: 2, Rt: 20, Rn: 21}},
		{"strb w22, [x23]", insn(0xf6, 0x02, 0x00, 0x39), Access{Write: true, Width: 0, Rt: 22, Rn: 23}},
	}
	for _, c := range cases {
		got, err := Decode(c.in)
		if err != nil || got != c.want {
			t.Errorf("%s: %+v %v, want %+v", c.name, got, err, c.want)
		}
	}
	if _, err := Decode(0xd503201f); err == nil { // nop
		t.Error("nop decoded as a load/store")
	}
}

func TestComplete(t *testing.T) {
	var r Regs
	r[8] = 0x1000
	a, _ := Decode(insn(0x07, 0x05, 0x80, 0x79)) // ldrsh x7, [x8, #2]
	a.Complete(&r, 0xfffe, 0)
	if r[7] != 0xffff_ffff_ffff_fffe {
		t.Fatalf("ldrsh: %#x", r[7])
	}
	r[4] = 0x2000
	a, _ = Decode(insn(0x83, 0x04, 0x41, 0xf8)) // ldr x3, [x4], #16
	a.Complete(&r, 0x1122334455667788, 0)
	if r[3] != 0x1122334455667788 || r[4] != 0x2010 {
		t.Fatalf("ldr post: %#x %#x", r[3], r[4])
	}
	r[5], r[6] = 0xaabbccdd_12345678, 0x3000
	a, _ = Decode(insn(0xc5, 0xcc, 0x1f, 0xb8)) // str w5, [x6, #-4]!
	if lo, _ := a.StoreValue(&r); lo != 0x12345678 {
		t.Fatalf("str value %#x", lo)
	}
	a.Complete(&r, 0, 0)
	if r[6] != 0x2ffc {
		t.Fatalf("str pre: %#x", r[6])
	}
	// ISV path: a 32-bit load into x9 (ESR from a lower-EL data abort).
	esr := uint64(ECDataAbortLower)<<26 | 1<<24 | 2<<22 | 9<<16
	if a, ok := FromESR(esr); !ok || a.Width != 2 || a.Rt != 9 || a.Write {
		t.Fatalf("FromESR %+v", a)
	}
}

func TestTraceEvent(t *testing.T) {
	b := TraceEvent{CPU: 3, Write: true, Width: 2, PC: 0x1, Addr: 0x2, Data: 0x3}.Encode()
	if binary.LittleEndian.Uint32(b) != 2|1<<5|3<<16 || binary.LittleEndian.Uint64(b[16:]) != 2 {
		t.Fatalf("%x", b)
	}
}
