package sysreg

import (
	"os"
	"testing"
)

const asmFile = "../../../board/goboot/sysreg_arm64.s"

// Encodings checked against what the GNU/LLVM assemblers produce and what
// board/applem1 hand-encodes (mrs x0, hcr_el2 = 0xd53c1100).
func TestEncodings(t *testing.T) {
	cases := map[string][2]uint32{
		"HCR_EL2":   {0xd53c1100, 0xd51c1100},
		"VTTBR_EL2": {0xd53c2100, 0xd51c2100},
		"MIDR_EL1":  {0xd5380000, 0xd5180000},
		"MPIDR_EL1": {0xd53800a0, 0xd51800a0},
		"OSLAR_EL1": {0xd5301080, 0xd5101080},
		"HID0":      {0xd538f000, 0xd518f000},
	}
	for name, want := range cases {
		r := Regs[Find(name)]
		if r.MRS(0) != want[0] || r.MSR(0) != want[1] {
			t.Errorf("%s: mrs %#x msr %#x, want %#x %#x", name, r.MRS(0), r.MSR(0), want[0], want[1])
		}
	}
}

func TestUniqueNames(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Regs {
		if seen[r.Name] {
			t.Fatalf("%s twice", r.Name)
		}
		seen[r.Name] = true
	}
}

// TestAsmUpToDate keeps board/goboot/sysreg_arm64.s generated from Regs.
func TestAsmUpToDate(t *testing.T) {
	want := Asm()
	if os.Getenv("UPDATE_SYSREG") != "" {
		if err := os.WriteFile(asmFile, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(asmFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatal("board/goboot/sysreg_arm64.s is stale: UPDATE_SYSREG=1 go test ./pkg/goboot/sysreg")
	}
}
