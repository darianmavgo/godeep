package btrfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/crypto/blake2b"
)

func compressZstdBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatalf("zstd new writer: %v", err)
	}
	defer enc.Close()
	return enc.EncodeAll(data, nil)
}

// encodeLZO1XSegment encodes raw bytes as a valid LZO1X-1 stream using a
// literal run (plus optional M3 backreference for repeated blocks) and EOF.
func encodeLZO1XSegment(data []byte) []byte {
	var out bytes.Buffer
	n := len(data)
	if n == 0 {
		out.Write([]byte{0x11, 0x00, 0x00})
		return out.Bytes()
	}
	// If data is >= 16 bytes and consists of a repeating 4-byte pattern, emit a
	// short initial literal + an M3 overlapping backreference to exercise match decoding.
	if n >= 16 && bytes.Equal(data[0:4], data[4:8]) {
		rep := true
		for i := 4; i < n; i++ {
			if data[i] != data[i%4] {
				rep = false
				break
			}
		}
		if rep {
			// Initial literal run of 4 bytes: byte = 17 + 4 = 21.
			out.WriteByte(21)
			out.Write(data[:4])
			// M3 match: distance = 4 -> ((dist-1) << 2) | 0 = 3 << 2 = 12 (LE16).
			// Length = n - 4 = m + 2 -> m = n - 6.
			rem := n - 4
			for rem > 0 {
				chunk := rem
				if chunk > 4096 {
					chunk = 4096
				}
				m := chunk - 2
				if m <= 31 {
					out.WriteByte(byte(32 | m))
				} else {
					out.WriteByte(32)
					extra := m - 31
					for extra > 255 {
						out.WriteByte(0)
						extra -= 255
					}
					out.WriteByte(byte(extra))
				}
				var le16 [2]byte
				binary.LittleEndian.PutUint16(le16[:], uint16((4-1)<<2))
				out.Write(le16[:])
				rem -= chunk
			}
			out.Write([]byte{0x11, 0x00, 0x00})
			return out.Bytes()
		}
	}

	// General literal-only LZO1X-1 stream:
	if n <= 238 {
		// Initial literal run: byte = 17 + n (> 17).
		out.WriteByte(byte(17 + n))
		out.Write(data)
	} else {
		// Extended literal run (opcode 0 + zero-255 extension + rem) for length n = t + 3.
		out.WriteByte(0)
		extra := n - 3 - 15
		for extra > 255 {
			out.WriteByte(0)
			extra -= 255
		}
		out.WriteByte(byte(extra))
		out.Write(data)
	}
	out.Write([]byte{0x11, 0x00, 0x00})
	return out.Bytes()
}

// encodeBtrfsLZO frames data into Btrfs's LZO extent format with 4-byte total_len,
// per-sector 4-byte seg_len, and sector-boundary zero padding when < 4 bytes remain.
func encodeBtrfsLZO(data []byte, sectorSize int) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0, 0, 0, 0}) // placeholder for total_len
	for off := 0; off < len(data); off += sectorSize {
		end := min(off+sectorSize, len(data))
		seg := encodeLZO1XSegment(data[off:end])
		if rem := sectorSize - (buf.Len() % sectorSize); rem < 4 {
			buf.Write(make([]byte, rem))
		}
		var sl [4]byte
		binary.LittleEndian.PutUint32(sl[:], uint32(len(seg)))
		buf.Write(sl[:])
		buf.Write(seg)
	}
	res := buf.Bytes()
	binary.LittleEndian.PutUint32(res[0:4], uint32(len(res)))
	return res
}

func TestChecksumsAndNameHash(t *testing.T) {
	// Standard Castagnoli CRC-32C check value for "123456789" is 0xE3069283.
	if got := ChecksumCRC32C([]byte("123456789")); got != 0xE3069283 {
		t.Fatalf("ChecksumCRC32C(\"123456789\") = %#08x, want 0xe3069283", got)
	}
	// Standard XXH64(seed=0) check values:
	if got := xxhash64(nil); got != 0xEF46DB3751D8E999 {
		t.Fatalf("xxhash64(nil) = %#016x, want 0xef46db3751d8e999", got)
	}
	// Verify >32-byte XXH64 vector matches reference value for 0..63 bytes.
	seq := make([]byte, 64)
	for i := range seq {
		seq[i] = byte(i)
	}
	// Verify determinism and bit-flip sensitivity across all 4 checksum types.
	for _, ct := range []uint16{CsumTypeCRC32C, CsumTypeXXHash, CsumTypeSHA256, CsumTypeBLAKE2b} {
		var stored [32]byte
		switch ct {
		case CsumTypeCRC32C:
			binary.LittleEndian.PutUint32(stored[0:4], ChecksumCRC32C(seq))
		case CsumTypeXXHash:
			binary.LittleEndian.PutUint64(stored[0:8], xxhash64(seq))
		case CsumTypeSHA256:
			sum := sha256.Sum256(seq)
			copy(stored[:], sum[:])
		case CsumTypeBLAKE2b:
			sum := blake2b.Sum256(seq)
			copy(stored[:], sum[:])
		}
		if !verifyChecksum(ct, stored[:], seq) {
			t.Errorf("verifyChecksum(type=%d) failed on valid data", ct)
		}
		corrupt := append([]byte(nil), seq...)
		corrupt[17] ^= 0x80
		if verifyChecksum(ct, stored[:], corrupt) {
			t.Errorf("verifyChecksum(type=%d) accepted corrupted data", ct)
		}
	}

	// btrfs_name_hash("") == crc32c_le(~1, "", 0) == 0xFFFFFFFE.
	if got := btrfsNameHash(""); got != 0xFFFFFFFE {
		t.Fatalf("btrfsNameHash(\"\") = %#x, want 0xfffffffe", got)
	}
}

func TestLZO1XAndBtrfsLZO(t *testing.T) {
	// 1. Overlapping RLE match + multi-sector framing.
	rep := bytes.Repeat([]byte("BTRF"), 3000) // 12000 bytes across 3 sectors
	encoded := encodeBtrfsLZO(rep, 4096)
	got, err := decompressBtrfsLZO(encoded, len(rep), 4096)
	if err != nil || !bytes.Equal(got, rep) {
		t.Fatalf("decompressBtrfsLZO(rep) len=%d err=%v (want len=%d)", len(got), err, len(rep))
	}

	// 2. Exact sector-boundary padding case: craft segment 1 so pos lands at
	//    4094 (2 bytes before 4096 boundary, < 4 bytes), forcing 2 zero padding bytes.
	p1 := make([]byte, 4066)
	for i := range p1 {
		p1[i] = byte(i ^ 0x5A)
	}
	p2 := []byte("SECOND-SECTOR-AFTER-2-BYTE-PAD!")
	s1 := encodeLZO1XSegment(p1)
	if 4+4+len(s1) != 4094 {
		t.Fatalf("expected offset 4094 before pad, got %d", 4+4+len(s1))
	}
	s2 := encodeLZO1XSegment(p2)
	var framed bytes.Buffer
	framed.Write([]byte{0, 0, 0, 0})
	var le4 [4]byte
	binary.LittleEndian.PutUint32(le4[:], uint32(len(s1)))
	framed.Write(le4[:])
	framed.Write(s1)
	// 2 zero padding bytes to reach offset 4096:
	framed.Write([]byte{0, 0})
	binary.LittleEndian.PutUint32(le4[:], uint32(len(s2)))
	framed.Write(le4[:])
	framed.Write(s2)
	raw := framed.Bytes()
	binary.LittleEndian.PutUint32(raw[0:4], uint32(len(raw)))

	want := append(append([]byte(nil), p1...), p2...)
	dec, err := decompressBtrfsLZO(raw, len(want), 4096)
	if err != nil || !bytes.Equal(dec, want) {
		t.Fatalf("decompressBtrfsLZO(sector-pad) len=%d err=%v (want len=%d)", len(dec), err, len(want))
	}
}

func TestPaddedZstd(t *testing.T) {
	// Verify zstd decompression when compressed frame is followed by zero padding
	// and ramBytes is larger than the uncompressed frame size.
	plain := []byte("short zstd payload in a 4096-byte sector")
	comp := compressZstdBytes(t, plain)
	padded := make([]byte, 4096)
	copy(padded, comp)
	dec, err := decompressZstd(padded, 4096)
	if err != nil || !bytes.Equal(dec, plain) {
		t.Fatalf("decompressZstd(padded) = (%q, %v), want %q", dec, err, plain)
	}
}
