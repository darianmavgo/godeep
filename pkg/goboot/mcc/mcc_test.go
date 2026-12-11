package mcc

import "testing"

func TestRegion(t *testing.T) {
	// TZ0 pages 0x1000..0x13ff above 1 TB: 4 MB at DRAM + 16 MB.
	c := Region(0x1000, 0x13ff, 0x10000000000)
	if c.Base != 0x10001000000 || c.Size != 0x400000 {
		t.Fatalf("%#x %#x", c.Base, c.Size)
	}
}
