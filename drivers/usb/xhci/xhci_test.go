package xhci

import (
	"testing"

	"godeep/drivers/usb"
)

func TestInterval(t *testing.T) {
	for _, c := range []struct {
		s    usb.Speed
		b    byte
		want int
	}{{usb.Full, 1, 3}, {usb.Full, 10, 6}, {usb.Low, 255, 10}, {usb.High, 4, 3}, {usb.Super, 1, 0}} {
		if got := interval(c.s, c.b); got != c.want {
			t.Errorf("interval(%v, %d) = %d, want %d", c.s, c.b, got, c.want)
		}
	}
}
