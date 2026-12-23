package smc

import (
	"errors"
	"testing"
)

func TestEventString(t *testing.T) {
	for raw, want := range map[uint32]string{
		0x72010601: "power button pressed (event 0x72010601)",
		0x72010600: "power button released (event 0x72010600)",
		0x72030100: "lid closed (event 0x72030100)",
		0x72030001: "lid opened (event 0x72030001)",
	} {
		if got := DecodeEvent(raw).String(); got != want {
			t.Errorf("%#x: got %q, want %q", raw, got, want)
		}
	}
}

func TestHeldNow(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		err  error
		want bool
	}{
		{[]byte{1}, nil, true},
		{[]byte{0}, nil, false},
		{nil, nil, false},
		{[]byte{1}, errors.New("no such key"), false},
	} {
		if got := heldNow(c.b, c.err); got != c.want {
			t.Errorf("heldNow(% x, %v) = %v", c.b, c.err, got)
		}
	}
}
