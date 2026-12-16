package asc

import (
	"encoding/binary"
	"fmt"
	"slices"

	"godeep/kernel/mmio"
)

// Where the AOP's and the PMP's memory says its boot arguments are, and how
// long they are.
const (
	bootargsOffset = 0x22c
	bootargsSize   = 0x230
)

var le = binary.LittleEndian

// FourCC is a boot argument's key.
func FourCC(s string) uint32 { return binary.BigEndian.Uint32([]byte(s)) }

// PatchBootArgs changes a halted coprocessor's boot arguments where they
// lie in its memory, writing only the words that differ.
func PatchBootArgs(sram mmio.Regs, size uint64, values map[uint32]uint64, logf func(string, ...any)) error {
	off, n := uint64(sram.Read32(bootargsOffset)), uint64(sram.Read32(bootargsSize))
	if n == 0 || n > 0x10000 || off+n > size {
		return fmt.Errorf("asc: implausible boot arguments: %#x bytes at %#x of %#x", n, off, size)
	}
	lo, hi := off&^3, (off+n+3)&^3
	raw := make([]byte, hi-lo)
	for i := range len(raw) / 4 {
		le.PutUint32(raw[4*i:], sram.Read32(lo+uint64(4*i)))
	}
	old := slices.Clone(raw)
	found, err := patchArgs(raw[off-lo:off-lo+n], values)
	if err != nil {
		return err
	}
	for i := 0; i < len(raw); i += 4 {
		if v := le.Uint32(raw[i:]); v != le.Uint32(old[i:]) {
			sram.Write32(lo+uint64(i), v)
		}
	}
	logf("boot arguments: %#x bytes at %#x, %d of %d keys set", n, off, len(found), len(values))
	return nil
}

// patchArgs sets values in the firmware's boot arguments: key, length,
// value, one after another. It reports the keys it found.
func patchArgs(b []byte, values map[uint32]uint64) (found []uint32, err error) {
	for i := 0; i < len(b); {
		if i+8 > len(b) {
			return found, fmt.Errorf("asc: boot arguments end inside a header at %#x", i)
		}
		key, n := le.Uint32(b[i:]), int(le.Uint32(b[i+4:]))
		i += 8
		if n < 0 || n > len(b)-i {
			return found, fmt.Errorf("asc: boot argument %#x is %#x bytes long at %#x of %#x", key, n, i, len(b))
		}
		if v, ok := values[key]; ok {
			var x [8]byte
			le.PutUint64(x[:], v)
			clear(b[i : i+n])
			copy(b[i:i+n], x[:])
			found = append(found, key)
		}
		i += n
	}
	return found, nil
}
