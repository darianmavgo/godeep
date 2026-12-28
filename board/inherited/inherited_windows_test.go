package inherited

import (
	"encoding/binary"
	"testing"
)

func TestHandleIn(t *testing.T) {
	b := binary.LittleEndian.AppendUint32(nil, 5)
	b = append(b, 0x41, 0x41, 0x41, 0x09, 0) // the last isn't open
	for _, h := range []uint64{4, 8, 12, 0x1234, 0x99} {
		b = binary.LittleEndian.AppendUint64(b, h)
	}
	if h, ok := handleIn(b, 3); !ok || h != 0x1234 {
		t.Errorf("file 3: %#x, %v", h, ok)
	}
	for _, n := range []int{-1, 4, 5} {
		if h, ok := handleIn(b, n); ok {
			t.Errorf("file %d: %#x", n, h)
		}
	}
	for l := range b {
		if h, ok := handleIn(b[:l], 3); ok {
			t.Errorf("%d bytes: %#x", l, h)
		}
	}
}
