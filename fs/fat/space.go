package fat

import (
	"encoding/binary"
	"errors"
)

// Space is the bytes the volume's files can take and how many are free,
// counted from the FAT (FSInfo is only a hint).
func (f *FS) Space() (total, free int64, err error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	n := f.free
	if !f.dirty {
		if n, err = f.countFree(); err != nil {
			return 0, 0, err
		}
	}
	return int64(f.clusters) * f.clusterLen, n * f.clusterLen, nil
}

// countFree counts the free clusters, reading the FAT in large pieces.
// Called with f.mu held.
func (f *FS) countFree() (int64, error) {
	if f.bits == 12 {
		return 0, errors.New("fat: free space of FAT12 is not supported")
	}
	width := f.bits / 8
	buf := make([]byte, 1<<20)
	var free int64
	off := f.entryOff(2, 0)
	for left := int64(f.clusters) * int64(width); left > 0; {
		b := buf[:min(left, int64(len(buf)))]
		if _, err := f.r.ReadAt(b, off); err != nil {
			return 0, err
		}
		free += freeEntries(b, width)
		off += int64(len(b))
		left -= int64(len(b))
	}
	return free, nil
}

// freeEntries counts the zero entries in a piece of a FAT, width bytes each.
// The top four bits of a FAT32 entry are reserved and don't count.
func freeEntries(b []byte, width int) (n int64) {
	for ; len(b) >= width; b = b[width:] {
		if width == 2 && binary.LittleEndian.Uint16(b) == 0 ||
			width == 4 && binary.LittleEndian.Uint32(b)&0x0fffffff == 0 {
			n++
		}
	}
	return n
}
