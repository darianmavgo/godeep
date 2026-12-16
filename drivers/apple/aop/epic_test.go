package aop

import "testing"

func TestEPIC(t *testing.T) {
	in := epic{seq: 3, subtype: subSetProperty, tag: 2, category: catNotify, data: []byte("data")}
	b := in.encode()
	if len(b) != 44 || b[0] != 2 || b[20] != 2 {
		t.Errorf("encoded % x", b)
	}
	out, err := decodeEPIC(b)
	if err != nil || out.seq != 3 || out.subtype != subSetProperty || out.tag != 2 || out.category != catNotify || string(out.data) != "data" {
		t.Errorf("decoded %+v, %v", out, err)
	}
	if _, err := decodeEPIC(b[:39]); err == nil {
		t.Error("short header")
	}
	a := make([]byte, 44)
	copy(a, "las")
	a[32] = 5
	if n, c, err := decodeAnnounce(a); n != "las" || c != 5 || err != nil {
		t.Errorf("announce: %q %d %v", n, c, err)
	}
}
