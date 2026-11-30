package hda

import (
	"context"
	"strings"
	"testing"

	"godeep/kernel/mmio"
)

func TestHDAInit(t *testing.T) {
	f := mmio.NewFake()
	// VMAJ=1, VMIN=0, OSS=4 (bits 15:12), ISS=4 (bits 11:8) -> GCAP=0x4401
	f.Set(regGCAP, (1<<24)|(0<<16)|0x4401)
	// STATESTS (upper 16 bits of 0x0C) = codec 0 present (0x0001)
	f.Set(regWAKEEN, 0x0001<<16)

	c, err := Init(context.Background(), f)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	desc := c.Description()
	if !strings.Contains(desc, "Intel HDA v1.0") || !strings.Contains(desc, "4 out / 4 in") || !strings.Contains(desc, "0x0001") {
		t.Fatalf("unexpected description: %q", desc)
	}
}
