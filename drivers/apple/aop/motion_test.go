package aop

import (
	"bytes"
	"math"
	"testing"
)

func TestLocation0(t *testing.T) {
	pkt := func(loc uint32, v string) []byte {
		return append(le.AppendUint32(le.AppendUint32(nil, loc), uint32(len(v))), v...)
	}
	two := append(append([]byte{2, 0, 2, 1}, pkt(3, "other")...), pkt(0, "mine")...)
	if got, err := location0(two); err != nil || !bytes.Equal(got, []byte("mine")) {
		t.Fatalf("location0 = %q, %v", got, err)
	}
	for _, bad := range [][]byte{nil, {2, 0, 1, 1}, {2, 0, 1, 2, 0, 0, 0, 0, 0, 0, 0, 0}, two[:len(two)-1],
		{2, 0, 1, 1, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}} {
		if got, err := location0(bad); err == nil {
			t.Errorf("location0(% x) = % x, want an error", bad, got)
		}
	}
}

func TestVector(t *testing.T) {
	d := make([]byte, motionReportLen)
	le.PutUint32(d[6:], 1352)
	z := int32(-65536)
	le.PutUint32(d[14:], uint32(z))
	v, ok := vector(d, accelScale)
	if !ok || v[0] <= 0 || v[1] != 0 || math.Abs(v[2]+standardGravity) > 0.01 {
		t.Fatalf("vector = %v, %v", v, ok)
	}
	if _, ok := vector(d[:21], accelScale); ok {
		t.Fatal("a short report decoded")
	}
}
