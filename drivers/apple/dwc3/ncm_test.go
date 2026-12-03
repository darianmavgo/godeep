package dwc3

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestEP0OutTRBLen(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{0, 64},
		{1, 64},
		{4, 64}, // SET_NTB_INPUT_SIZE
		{64, 64},
		{65, 128},
		{512, 512},
		{1024, 512},
	}
	for _, tc := range cases {
		if got := ep0OutTRBLen(tc.in); got != tc.want {
			t.Errorf("ep0OutTRBLen(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestNCMNTBParameters(t *testing.T) {
	b := ncmNTBParameters()
	if len(b) != 28 {
		t.Fatalf("len = %d, want 28", len(b))
	}
	if got := binary.LittleEndian.Uint16(b[0:]); got != 28 {
		t.Errorf("wLength = %d, want 28", got)
	}
	if got := binary.LittleEndian.Uint32(b[4:]); got < 2048 {
		t.Errorf("dwNtbInMaxSize = %d, want >= 2048", got)
	}
	// Windows 11 UsbNcm.sys requires divisors to be powers of 2 >= 4.
	for name, off := range map[string]int{"wNdpInDivisor": 8, "wNdpInAlignment": 12, "wNdpOutDivisor": 20, "wNdpOutAlignment": 24} {
		v := binary.LittleEndian.Uint16(b[off:])
		if v < 4 || v&(v-1) != 0 {
			t.Errorf("%s = %d, want power of 2 >= 4", name, v)
		}
	}
}

func TestNTB16RoundTrip(t *testing.T) {
	for _, size := range []int{60, 484 /* total=512 */, 1514} {
		frame := make([]byte, size)
		for i := range frame {
			frame[i] = byte(i*31 + 7)
		}
		buf := make([]byte, ntbMaxSize)
		n := packNTB16(buf, frame, 42)
		if n != ntb16Hdr+size {
			t.Fatalf("size %d: packNTB16 = %d, want %d", size, n, ntb16Hdr+size)
		}
		if n%512 == 0 {
			buf[n] = 0
			n++
			binary.LittleEndian.PutUint16(buf[8:], uint16(n))
		}
		got := unpackNTB16(buf[:n])
		if len(got) != 1 || !bytes.Equal(got[0], frame) {
			t.Fatalf("size %d: unpackNTB16 mismatch (got %d frames)", size, len(got))
		}
	}
}
