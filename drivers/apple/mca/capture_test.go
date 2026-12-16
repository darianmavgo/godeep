package mca

import "testing"

func TestRXConf(t *testing.T) {
	// frontend 0, two 32-bit slots
	if v, err := RXConf(0, 2, 32); v != 0x1b101 || err != nil {
		t.Errorf("%#x %v", v, err)
	}
	if _, err := RXConf(0, 2, 31); err == nil {
		t.Error("31-bit slots accepted")
	}
}
