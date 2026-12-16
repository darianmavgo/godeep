package asc

import (
	"bytes"
	"testing"
)

func TestPatchArgs(t *testing.T) {
	arg := func(k string, v ...byte) []byte {
		b := make([]byte, 8)
		le.PutUint32(b, FourCC(k))
		le.PutUint32(b[4:], uint32(len(v)))
		return append(b, v...)
	}
	b := append(append(arg("EC0p", 1, 1, 1, 1), arg("keep", 9, 9)...), arg("alig", 0, 0, 0, 0, 0, 0, 0, 1)...)
	found, err := patchArgs(b, map[uint32]uint64{FourCC("EC0p"): 0x20000, FourCC("alig"): 64, FourCC("none"): 1})
	want := append(append(arg("EC0p", 0, 0, 2, 0), arg("keep", 9, 9)...), arg("alig", 64, 0, 0, 0, 0, 0, 0, 0)...)
	if err != nil || len(found) != 2 || !bytes.Equal(b, want) {
		t.Errorf("found %x, %v\n% x\n% x", found, err, b, want)
	}
	if _, err := patchArgs(b[:len(b)-1], nil); err == nil {
		t.Error("truncated value")
	}
}
