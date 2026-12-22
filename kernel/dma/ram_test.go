package dma

import "testing"

func TestCached(t *testing.T) {
	for _, n := range []int{1, 16384, 100000} {
		b := Cached(n, 16384)
		if b.Phys%16384 != 0 || len(b.Bytes) < n || len(b.Bytes)%16384 != 0 || b.Size() != len(b.Bytes) {
			t.Errorf("%d bytes: %d at %#x", n, len(b.Bytes), b.Phys)
		}
	}
}
