package avd

import "testing"

func TestSpilt(t *testing.T) {
	b := make([]byte, spill)
	mark(b)
	if n := spilt(b); n != 0 {
		t.Errorf("untouched: %d", n)
	}
	b[0] = 0
	if n := spilt(b); n != 8 {
		t.Errorf("the first byte: %d", n)
	}
	b[1000] ^= 1
	if n := spilt(b); n != 1008 {
		t.Errorf("byte 1000: %d", n)
	}
	b[spill-1]++
	if n := spilt(b); n != spill {
		t.Errorf("the last byte: %d", n)
	}
}
