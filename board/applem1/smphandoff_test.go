package applem1

import (
	"strings"
	"testing"
)

func TestSMPDescribeEntry(t *testing.T) {
	var w [8]uint64
	w[preMPIDR] = 0x80000001
	w[preEL] = 2 << 2
	w[preHCR] = 1<<34 | 1<<27
	w[preSCTLR] = 1<<12 | 0x30c50830&^5 // I on, M and C off
	w[preSP] = 0x10004a40000
	w[preLR] = 0x10004a01234
	got := smpDescribeEntry(w)
	for _, want := range []string{"MPIDR 0x80000001", "EL2", "MMU off", "D-cache off", "I-cache on", "E2H 1, TGE 1", "SP 0x10004a40000", "LR 0x10004a01234"} {
		if !strings.Contains(got, want) {
			t.Errorf("smpDescribeEntry = %q, want %q in it", got, want)
		}
	}
	w[preEL] = 1 << 2
	if got := smpDescribeEntry(w); strings.Contains(got, "SCTLR") || !strings.Contains(got, "EL1") {
		t.Errorf("at EL1: %q", got)
	}
}

func TestSMPCheckpointName(t *testing.T) {
	for k := uint64(0); k <= 7; k++ {
		if smpCheckpointName(k) == "" {
			t.Errorf("checkpoint %d has no name", k)
		}
	}
	if !strings.Contains(smpCheckpointName(smpStubDone), "stub") {
		t.Error("stub checkpoint")
	}
}
