package spmi

import "testing"

func TestPackCommand(t *testing.T) {
	// Extended Register Write Long, 1 byte (len-1 = 0), SID 0xf, addr 0x6001 (boot_stage)
	got := pack(cmdExtWriteL|0, 0xf, 0x6001)
	want := uint32(0x30) | uint32(0xf)<<8 | uint32(0x6001)<<16 | 1<<15
	if got != want {
		t.Errorf("pack(extWriteL 1B, sid=0xf, 0x6001) = %#08x, want %#08x", got, want)
	}

	// Extended Register Read Long, 6 bytes (len-1 = 5), SID 0xf, addr 0x1411 (rtc_offset)
	got = pack(cmdExtReadL|5, 0xf, 0x1411)
	want = uint32(0x3d) | uint32(0xf)<<8 | uint32(0x1411)<<16 | 1<<15
	if got != want {
		t.Errorf("pack(extReadL 6B, sid=0xf, 0x1411) = %#08x, want %#08x", got, want)
	}
}

func TestPackDataWords(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want []uint32
	}{
		{"1 byte", []byte{0x30}, []uint32{0x00000030}},
		{"4 bytes", []byte{0x01, 0x02, 0x03, 0x04}, []uint32{0x04030201}},
		{"5 bytes", []byte{0x11, 0x22, 0x33, 0x44, 0x55}, []uint32{0x44332211, 0x00000055}},
		{"8 bytes", []byte{1, 2, 3, 4, 5, 6, 7, 8}, []uint32{0x04030201, 0x08070605}},
	}
	for _, tc := range cases {
		got := packDataWords(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("%s: len = %d, want %d", tc.name, len(got), len(tc.want))
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: word[%d] = %#08x, want %#08x", tc.name, i, got[i], tc.want[i])
			}
		}
	}
}
