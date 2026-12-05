package audio

import "testing"

// The three ID bytes as Linux's cirrus_read_device_id decodes them.
func TestDeviceID(t *testing.T) {
	if got := DeviceID([]byte{0x42, 0xa8, 0x4f}); got != csChipID {
		t.Fatalf("%#x, want %#x", got, csChipID)
	}
	if got := DeviceID([]byte{0x42, 0xa8, 0x30}); got == csChipID {
		t.Fatalf("%#x accepted", got)
	}
}
