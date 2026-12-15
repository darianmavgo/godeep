package xhci

import (
	"encoding/binary"
	"testing"
)

func TestPackSample(t *testing.T) {
	var dst [4]byte
	packSample(dst[:], 2, 1, -1)
	left := int16(binary.LittleEndian.Uint16(dst[0:2]))
	right := int16(binary.LittleEndian.Uint16(dst[2:4]))
	if left != 32767 || right != -32767 {
		t.Fatalf("stereo %d %d", left, right)
	}
	packSample(dst[:], 1, 0.5, 0)
	if got := int16(binary.LittleEndian.Uint16(dst[0:2])); got != 16383 && got != 16384 {
		t.Fatalf("mono %d", got)
	}
}
