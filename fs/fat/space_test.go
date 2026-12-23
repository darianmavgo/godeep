package fat

import "testing"

func TestFreeEntries(t *testing.T) {
	fat32 := []byte{0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0xf0, 0xff, 0xff, 0xff, 0x0f, 0, 0, 1, 0}
	if n := freeEntries(fat32, 4); n != 2 { // the third is free with reserved bits set
		t.Errorf("FAT32: %d free, want 2", n)
	}
	fat16 := []byte{0, 0, 3, 0, 0, 1, 0xff, 0xff, 0, 0}
	if n := freeEntries(fat16, 2); n != 2 {
		t.Errorf("FAT16: %d free, want 2", n)
	}
	if n := freeEntries(nil, 4); n != 0 {
		t.Errorf("empty: %d", n)
	}
}
