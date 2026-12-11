package cpuinit

import (
	"encoding/binary"
	"testing"

	"godeep/pkg/goboot/sysreg"
)

// final runs a program over registers that all start at start, and
// returns each register's final value: what m1n1's sequence of reg_set /
// reg_clr / reg_mask leaves (values transcribed from m1n1 bc79acc).
func final(t *testing.T, part, rev int, ecore bool, start uint64) map[string]uint64 {
	t.Helper()
	p, err := Program(part, rev, ecore)
	if err != nil {
		t.Fatal(err)
	}
	regs := map[sysreg.Index]uint64{}
	Apply(p, 0x10103, func(i sysreg.Index) uint64 {
		if v, ok := regs[i]; ok {
			return v
		}
		return start
	}, func(i sysreg.Index, v uint64) { regs[i] = v })
	out := map[string]uint64{}
	for i, v := range regs {
		out[sysreg.Regs[i].Name] = v
	}
	return out
}

func TestFirestormRev11FromZero(t *testing.T) {
	got := final(t, PartT6000Firestorm, 0x11, false, 0)
	want := map[string]uint64{
		"OSLAR_EL1":   0,
		"HID0":        1<<45 | 1<<28 | 1<<36,
		"HID1":        1<<58 | 1<<60,
		"HID3":        0,
		"HID4":        1<<11 | 1<<44 | 3<<40 | 1<<49 | 1<<53,
		"HID5":        1 << 61,
		"HID7":        1<<20 | 1<<16 | 3<<24,
		"HID9":        1<<26 | 1<<29 | 1<<48 | 1<<55,
		"HID11":       1<<59 | 1<<15,
		"HID13":       12<<60 | 4<<14,
		"HID14":       1 << 32,
		"HID16":       1<<56 | 1<<59 | 1<<61 | 1<<62,
		"HID18":       1<<14 | 1<<49,
		"HID21":       0,
		"SIQ_CFG_EL1": 2,
		"AMX_CTX_EL1": 0x03,
		"AMX_CTL_EL1": 0x100,
		"CYC_OVRD":    2 << 24,
		"ACC_CFG":     3 << 2,
	}
	compare(t, got, want)
}

func TestFirestormRev00FromOnes(t *testing.T) {
	ones := ^uint64(0)
	got := final(t, PartT6000Firestorm, 0x00, false, ones)
	// Cleared bits must be gone, set bits present, masks applied.
	checks := map[string][2]uint64{ // mask, expected value under mask
		"HID1":     {1 << 54, 0},
		"HID3":     {1<<63 | 1<<44, 0},
		"HID4":     {3 << 40, 3 << 40},
		"HID13":    {0xf<<60 | 0xf<<14, 12<<60 | 4<<14},
		"HID21":    {1 << 19, 0},
		"CYC_OVRD": {3<<20 | 3<<22 | 3<<24 | 1, 2 << 24},
	}
	for reg, c := range checks {
		if got[reg]&c[0] != c[1] {
			t.Errorf("%s: %#x under %#x, want %#x", reg, got[reg]&c[0], c[0], c[1])
		}
	}
	if _, ok := got["HID18"]; !ok {
		t.Error("HID18 not touched")
	}
}

func TestIcestorm(t *testing.T) {
	got := final(t, PartT6000Icestorm, 0x11, true, 0)
	want := map[string]uint64{
		"OSLAR_EL1":   0,
		"EHID4":       1<<11 | 1<<44,
		"HID5":        1 << 61,
		"EHID9":       0,
		"EHID10":      1<<32 | 1<<49,
		"EHID20":      1<<15 | 1<<16 | 3<<21,
		"SIQ_CFG_EL1": 2,
		"AMX_CTX_EL1": 0x03,
		"AMX_CTL_EL1": 0x100,
		"CYC_OVRD":    2 << 24,
		"ACC_CFG":     3 << 2,
	}
	compare(t, got, want)
}

func compare(t *testing.T, got, want map[string]uint64) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %#x, want %#x", k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s touched, not expected", k)
		}
	}
}

func TestOtherParts(t *testing.T) {
	for _, part := range []int{0x22, 0x23, 0x28, 0x29, 0x48} {
		if _, err := Program(part, 0, false); err == nil {
			t.Errorf("part %#x accepted", part)
		}
	}
}

func TestMIDR(t *testing.T) {
	midr := uint64(0x611f0251) // implementer 0x61, variant 1, part 0x025, rev 1
	if Part(midr) != PartT6000Firestorm || Rev(midr) != 0x11 {
		t.Fatalf("part %#x rev %#x", Part(midr), Rev(midr))
	}
	if !IsECore(0x80000000) || IsECore(0x80010100) {
		t.Fatal("core type")
	}
}

func TestEncode(t *testing.T) {
	p, _ := Program(PartT6000Icestorm, 0, true)
	b := Encode(p)
	if len(b) != (len(p)+1)*OpSize {
		t.Fatal(len(b))
	}
	le := binary.LittleEndian
	if le.Uint32(b[len(p)*OpSize:]) != End {
		t.Fatal("no end marker")
	}
	if sysreg.Index(le.Uint32(b[OpSize:])) != p[1].Reg || le.Uint64(b[OpSize+16:]) != p[1].Set {
		t.Fatal("op 1 mis-encoded")
	}
}
