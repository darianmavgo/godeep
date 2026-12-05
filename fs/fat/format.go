package fat

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Format writes an empty FAT32 filesystem over the first size bytes of w
// (a whole disk, no partition table: what `mformat -F` makes), labelled
// label. It is how godeep's tools make a boot disk without mtools
// (cmd/godev parallels). 512-byte sectors; the cluster size follows
// Microsoft's FAT32 table, and too small a disk for FAT32 (fewer than
// 65525 clusters) is an error.
func Format(w io.WriterAt, size int64, label string) error {
	const bps = 512
	tot := size / bps
	if tot > 0xffffffff {
		return errors.New("fat: disk too large for FAT32")
	}
	var spc int64
	switch mb := size >> 20; {
	case mb <= 260:
		spc = 1
	case mb <= 8<<10:
		spc = 8
	case mb <= 16<<10:
		spc = 16
	case mb <= 32<<10:
		spc = 32
	default:
		spc = 64
	}
	const rsvd, nfats = 32, 2
	// FAT size: Microsoft's FAT32 specification, "FAT Type Determination".
	t1 := tot - rsvd
	t2 := (256*spc + nfats) / 2
	fatSz := (t1 + t2 - 1) / t2
	dataStart := rsvd + nfats*fatSz
	if dataStart >= tot {
		return errors.New("fat: disk too small")
	}
	clusters := (tot - dataStart) / spc
	if clusters < 65525 {
		return fmt.Errorf("fat: %d bytes is too small for FAT32 (%d clusters)", size, clusters)
	}
	if fatSz*bps/4 < clusters+2 {
		return errors.New("fat: internal error: FAT too small") // can't happen with the formula above
	}
	le := binary.LittleEndian

	// Boot sector (BPB).
	bs := make([]byte, bps)
	copy(bs, []byte{0xeb, 0x58, 0x90})
	copy(bs[3:11], "GODEEP  ")
	le.PutUint16(bs[11:], bps)
	bs[13] = byte(spc)
	le.PutUint16(bs[14:], rsvd)
	bs[16] = nfats
	bs[21] = 0xf8 // media: fixed disk
	le.PutUint16(bs[24:], 32)
	le.PutUint16(bs[26:], 64)
	le.PutUint32(bs[32:], uint32(tot))
	le.PutUint32(bs[36:], uint32(fatSz))
	le.PutUint32(bs[44:], 2) // root directory: cluster 2
	le.PutUint16(bs[48:], 1) // FSInfo
	le.PutUint16(bs[50:], 6) // backup boot sector
	bs[64] = 0x80
	bs[66] = 0x29 // extended boot signature
	le.PutUint32(bs[67:], uint32(time.Now().UnixNano()))
	lab := volumeLabel(label)
	copy(bs[71:82], lab[:])
	copy(bs[82:90], "FAT32   ")
	bs[510], bs[511] = 0x55, 0xaa

	// FSInfo: the root directory has the first cluster.
	fi := make([]byte, bps)
	le.PutUint32(fi[0:], 0x41615252)
	le.PutUint32(fi[484:], 0x61417272)
	le.PutUint32(fi[488:], uint32(clusters-1))
	le.PutUint32(fi[492:], 3)
	le.PutUint32(fi[508:], 0xaa550000)

	// Reserved sectors, both FATs and the root cluster start zeroed.
	zero := make([]byte, 64<<10)
	end := (dataStart + spc) * bps
	for off := int64(0); off < end; off += int64(len(zero)) {
		n := min(int64(len(zero)), end-off)
		if _, err := w.WriteAt(zero[:n], off); err != nil {
			return err
		}
	}
	for _, s := range []struct {
		b   []byte
		sec int64
	}{{bs, 0}, {fi, 1}, {bs, 6}, {fi, 7}} {
		if _, err := w.WriteAt(s.b, s.sec*bps); err != nil {
			return err
		}
	}
	// FAT entries 0 and 1 (media, clean), 2: the root directory's one cluster.
	head := make([]byte, 12)
	le.PutUint32(head[0:], 0x0ffffff8)
	le.PutUint32(head[4:], 0x0fffffff)
	le.PutUint32(head[8:], fat32EOC)
	for i := int64(0); i < nfats; i++ {
		if _, err := w.WriteAt(head, (rsvd+i*fatSz)*bps); err != nil {
			return err
		}
	}
	// The root directory's first entry: the volume label.
	if label != "" {
		e := make([]byte, 32)
		copy(e[0:11], lab[:])
		e[11] = 0x08 // ATTR_VOLUME_ID
		if _, err := w.WriteAt(e, dataStart*bps); err != nil {
			return err
		}
	}
	// The last byte, so a new file has the whole size.
	if _, err := w.WriteAt([]byte{0}, tot*bps-1); err != nil {
		return err
	}
	return nil
}

// volumeLabel is label as the 11 upper-case, space-padded bytes FAT keeps
// ("NO NAME" for none).
func volumeLabel(label string) [11]byte {
	var b [11]byte
	l := strings.ToUpper(label)
	if l == "" {
		l = "NO NAME"
	}
	copy(b[:], fmt.Sprintf("%-11.11s", l))
	return b
}
