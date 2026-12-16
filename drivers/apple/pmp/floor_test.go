package pmp

import (
	"bytes"
	"os"
	"testing"
)

// The tables are this Mac's, as its boot loader hands them to the firmware.
// Linux finds the second entry at 0x10848 and asks for 0x2002000300000000.
func TestFloor(t *testing.T) {
	devices, err := os.ReadFile("testdata/soc-device")
	if err != nil {
		t.Fatal(err)
	}
	ranges, err := os.ReadFile("testdata/ptd-range")
	if err != nil {
		t.Fatal(err)
	}
	f, err := floorFrom(nil, devices, ranges)
	if err != nil {
		t.Fatal(err)
	}
	if f.fast != 0x2002000300000000 || len(f.entries) != 3 || f.entries[0] != 0x10840 || f.entries[1] != 0x10848 || f.entries[2] != 0x10850 || f.end > 0x20000 {
		t.Errorf("%#x", f)
	}
	for _, bad := range [][]uint32{{0x21}, {0x20, 1}, {0x26, 1}, {0x21, 16}, {0x21, 1, 0x21, 2}, {0x21, 0}} {
		if _, err := floorFrom(bad, devices, ranges); err == nil {
			t.Errorf("%#x accepted", bad)
		}
	}
	if _, err := floorFrom(nil, bytes.Replace(devices, []byte("EACC0"), []byte("OTHER"), 1), ranges); err == nil {
		t.Error("accepted without the E cluster")
	}
	if _, err := floorFrom(nil, devices, ranges[:len(ranges)-1]); err == nil {
		t.Error("accepted a cut table")
	}
	if _, err := floorFrom(nil, devices, make([]byte, rangeRecord)); err == nil {
		t.Error("accepted without the ranges")
	}
}
