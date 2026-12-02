// Package sqlraw runs SQLite directly on a raw block device (a partition
// with no filesystem), after docs/mac/SQLiteFileSystemForAppleSilicon.md:
//
//	0x0000  superblock slot A (16 KiB)
//	0x4000  superblock slot B (16 KiB)
//	0x8000  main database region (SQLite offset N is device offset 0x8000+N)
//	  ...
//	end-W   WAL region (W: 1/8 of the device, 128 MiB to 1 GiB; 1/4 of a
//	        device under 512 MiB), up to the device's end rounded down to 16 KiB
//
// Every region is 16 KiB aligned (Apple Silicon's page size and a typical
// NVMe flash page). There is no shared-memory file: the database runs in
// EXCLUSIVE locking mode, so SQLite keeps the WAL index on the heap, and
// one process (this kernel) owns the device.
//
// The design doc puts the main database at 0x4000 and also puts superblock
// slot B there; slot B wins, and the database starts at 0x8000.
package sqlraw

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
)

const (
	Align      = 16 << 10 // region alignment and SQLite's page size
	slotA      = 0x0000
	slotB      = 0x4000
	dbOffset   = 0x8000
	sbBytes    = 4096 // the part of a slot that holds data (one 4 KiB block)
	minWAL     = 128 << 20
	maxWAL     = 1 << 30
	smallDisk  = 512 << 20
	minDevice  = 4 << 20
	version    = 1
	crcOffset  = sbBytes - 4
	labelBytes = 64
)

// Magic starts both superblock slots.
var Magic = [8]byte{'G', 'O', 'D', 'E', 'E', 'P', 'S', 'Q'}

// Superblock is one slot's contents (little-endian on disk).
type Superblock struct {
	Generation  uint64 // the slot with the highest valid generation wins
	BlockSize   uint32 // the device's block size when formatted
	DBOffset    uint64
	DBCapacity  uint64
	DBLength    uint64 // the main database's logical length in bytes
	WALOffset   uint64
	WALCapacity uint64
	WALLength   uint64 // the WAL's logical length (0: no WAL)
	DeviceBytes uint64
	Label       string // up to 64 bytes, for lsblk before mounting
}

// Layout computes a fresh superblock for a device of size bytes.
func Layout(size uint64, blockSize int, label string) (Superblock, error) {
	total := size / Align * Align
	if total < minDevice {
		return Superblock{}, fmt.Errorf("sqlraw: %d bytes is too small (at least %d)", size, minDevice)
	}
	if Align%blockSize != 0 {
		return Superblock{}, fmt.Errorf("sqlraw: block size %d doesn't divide %d", blockSize, Align)
	}
	if len(label) > labelBytes {
		return Superblock{}, fmt.Errorf("sqlraw: label longer than %d bytes", labelBytes)
	}
	wal := total / 8
	if total < smallDisk {
		wal = total / 4
	} else {
		wal = min(max(wal, minWAL), maxWAL)
	}
	wal = wal / Align * Align
	return Superblock{
		BlockSize:   uint32(blockSize),
		DBOffset:    dbOffset,
		DBCapacity:  total - wal - dbOffset,
		WALOffset:   total - wal,
		WALCapacity: wal,
		DeviceBytes: size,
		Label:       label,
	}, nil
}

func (s *Superblock) marshal() []byte {
	b := make([]byte, sbBytes)
	copy(b, Magic[:])
	le := binary.LittleEndian
	le.PutUint32(b[8:], version)
	le.PutUint32(b[12:], s.BlockSize)
	le.PutUint64(b[16:], s.Generation)
	le.PutUint64(b[24:], s.DBOffset)
	le.PutUint64(b[32:], s.DBCapacity)
	le.PutUint64(b[40:], s.DBLength)
	le.PutUint64(b[48:], s.WALOffset)
	le.PutUint64(b[56:], s.WALCapacity)
	le.PutUint64(b[64:], s.WALLength)
	le.PutUint64(b[72:], s.DeviceBytes)
	b[80] = byte(len(s.Label))
	copy(b[81:81+labelBytes], s.Label)
	le.PutUint32(b[crcOffset:], crc32.ChecksumIEEE(b[:crcOffset]))
	return b
}

var errBadSlot = errors.New("sqlraw: no valid superblock")

func unmarshal(b []byte) (Superblock, error) {
	if len(b) < sbBytes || [8]byte(b[:8]) != Magic {
		return Superblock{}, errBadSlot
	}
	le := binary.LittleEndian
	if le.Uint32(b[crcOffset:]) != crc32.ChecksumIEEE(b[:crcOffset]) {
		return Superblock{}, errors.New("sqlraw: superblock checksum mismatch")
	}
	if v := le.Uint32(b[8:]); v != version {
		return Superblock{}, fmt.Errorf("sqlraw: superblock version %d (want %d)", v, version)
	}
	s := Superblock{
		BlockSize:   le.Uint32(b[12:]),
		Generation:  le.Uint64(b[16:]),
		DBOffset:    le.Uint64(b[24:]),
		DBCapacity:  le.Uint64(b[32:]),
		DBLength:    le.Uint64(b[40:]),
		WALOffset:   le.Uint64(b[48:]),
		WALCapacity: le.Uint64(b[56:]),
		WALLength:   le.Uint64(b[64:]),
		DeviceBytes: le.Uint64(b[72:]),
	}
	n := min(int(b[80]), labelBytes)
	s.Label = string(b[81 : 81+n])
	if err := s.check(); err != nil {
		return Superblock{}, err
	}
	return s, nil
}

// check rejects a superblock whose regions overlap or run off the device.
func (s *Superblock) check() error {
	switch {
	case s.DBOffset%Align != 0 || s.WALOffset%Align != 0 || s.DBOffset < dbOffset:
		return errors.New("sqlraw: superblock regions aren't aligned")
	case s.DBOffset+s.DBCapacity > s.WALOffset || s.WALOffset+s.WALCapacity > s.DeviceBytes:
		return errors.New("sqlraw: superblock regions overlap or pass the device's end")
	case s.DBLength > s.DBCapacity || s.WALLength > s.WALCapacity:
		return errors.New("sqlraw: superblock lengths exceed their regions")
	}
	return nil
}

// Probe reports whether b (the device's first 32 KiB, or at least its
// first 4 KiB) holds an sqlraw superblock in either slot, and its label.
func Probe(b []byte) (label string, ok bool) {
	var best Superblock
	found := false
	for _, off := range []int{slotA, slotB} {
		if off+sbBytes > len(b) {
			continue
		}
		if s, err := unmarshal(b[off : off+sbBytes]); err == nil && (!found || s.Generation > best.Generation) {
			best, found = s, true
		}
	}
	return best.Label, found
}
