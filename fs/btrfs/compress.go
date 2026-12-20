package btrfs

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/klauspost/compress/zstd"
)

// Btrfs extent compression types (btrfs_file_extent_item.compression).
const (
	CompressNone uint8 = 0
	CompressZlib uint8 = 1
	CompressLZO  uint8 = 2
	CompressZstd uint8 = 3
)

const (
	// maxDecompressSize caps allocation on malformed extent headers.
	// Standard Btrfs compressed extents are at most 128 KiB uncompressed,
	// with a generous cap for non-standard/large inline extents.
	maxDecompressSize = 16 << 20 // 16 MiB
)

// decompressExtent decompresses a Btrfs compressed extent payload into an
// uncompressed byte slice of length ramBytes (or the full decoded stream if
// ramBytes == 0).
func decompressExtent(comp uint8, src []byte, ramBytes uint64, sectorSize uint32) ([]byte, error) {
	if ramBytes > maxDecompressSize {
		return nil, fmt.Errorf("btrfs: compressed extent ram_bytes %d exceeds limit", ramBytes)
	}
	switch comp {
	case CompressNone:
		out := make([]byte, len(src))
		copy(out, src)
		return out, nil
	case CompressZlib:
		return decompressZlib(src, int(ramBytes))
	case CompressLZO:
		return decompressBtrfsLZO(src, int(ramBytes), int(sectorSize))
	case CompressZstd:
		return decompressZstd(src, int(ramBytes))
	default:
		return nil, fmt.Errorf("btrfs: unsupported compression type %d", comp)
	}
}

func decompressZlib(src []byte, ramBytes int) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("btrfs: zlib init: %w", err)
	}
	defer zr.Close()
	if ramBytes > 0 {
		out := make([]byte, ramBytes)
		n, err := io.ReadFull(zr, out)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("btrfs: zlib read: %w", err)
		}
		return out[:n], nil
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxDecompressSize+1))
	if err != nil {
		return nil, fmt.Errorf("btrfs: zlib read: %w", err)
	}
	if len(out) > maxDecompressSize {
		return nil, errors.New("btrfs: zlib output exceeds limit")
	}
	return out, nil
}

func decompressZstd(src []byte, ramBytes int) ([]byte, error) {
	// Concurrency=1 avoids spawning background goroutines (required for bare-metal GOOS=godeep).
	zr, err := zstd.NewReader(bytes.NewReader(src), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, fmt.Errorf("btrfs: zstd init: %w", err)
	}
	defer zr.Close()

	// Btrfs pads compressed extents on disk with trailing zero bytes to a
	// sectorsize boundary. Reading exactly ramBytes stops at the end of the
	// zstd frame before the decoder attempts to parse trailing zero padding as
	// a subsequent frame header.
	if ramBytes > 0 {
		out := make([]byte, ramBytes)
		n, err := io.ReadFull(zr, out)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			if n > 0 && errors.Is(err, zstd.ErrMagicMismatch) {
				return out[:n], nil
			}
			return nil, fmt.Errorf("btrfs: zstd read: %w", err)
		}
		return out[:n], nil
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxDecompressSize+1))
	if err != nil {
		return nil, fmt.Errorf("btrfs: zstd read: %w", err)
	}
	if len(out) > maxDecompressSize {
		return nil, errors.New("btrfs: zstd output exceeds limit")
	}
	return out, nil
}

// decompressBtrfsLZO decodes a Btrfs LZO-compressed extent (fs/btrfs/lzo.c).
//
// Format:
//   - 4-byte LE total_len (includes this 4-byte header and any sector padding)
//   - Sequence of segments, each compressing up to one sector (typically 4096B):
//     - If fewer than 4 bytes remain before the next sectorSize boundary, skip
//       the zero padding bytes to align to the next sector.
//     - 4-byte LE seg_len
//     - seg_len bytes of LZO1X-1 compressed data.
func decompressBtrfsLZO(src []byte, ramBytes int, sectorSize int) ([]byte, error) {
	if len(src) < 4 {
		return nil, errors.New("btrfs: truncated LZO extent header")
	}
	if sectorSize < 4096 {
		sectorSize = 4096
	}
	totalLen := int(binary.LittleEndian.Uint32(src[0:4]))
	if totalLen < 4 || totalLen > len(src) {
		return nil, fmt.Errorf("btrfs: invalid LZO total length %d (buf %d)", totalLen, len(src))
	}

	var out []byte
	if ramBytes > 0 {
		out = make([]byte, 0, ramBytes)
	}

	pos := 4
	for pos < totalLen {
		// Segment headers never cross a sector boundary (at most 3 padding bytes).
		if rem := sectorSize - (pos % sectorSize); rem < 4 {
			pos += rem
			if pos >= totalLen {
				break
			}
		}
		if pos+4 > totalLen {
			return nil, errors.New("btrfs: truncated LZO segment header")
		}
		segLen := int(binary.LittleEndian.Uint32(src[pos : pos+4]))
		pos += 4
		if segLen == 0 || pos+segLen > totalLen {
			return nil, fmt.Errorf("btrfs: invalid LZO segment length %d at %d (total %d)", segLen, pos, totalLen)
		}
		seg, err := lzo1xDecompress(src[pos:pos+segLen], sectorSize)
		if err != nil {
			return nil, fmt.Errorf("btrfs: LZO segment at %d: %w", pos, err)
		}
		out = append(out, seg...)
		pos += segLen
		if ramBytes > 0 && len(out) >= ramBytes {
			break
		}
	}
	if ramBytes > 0 && len(out) > ramBytes {
		out = out[:ramBytes]
	}
	return out, nil
}

// lzo1xDecompress is a pure-Go bounds-checked LZO1X-1 decompressor matching
// Linux lib/lzo/lzo1x_decompress_safe.c (including optional version header).
func lzo1xDecompress(in []byte, maxOut int) ([]byte, error) {
	if len(in) == 0 {
		return nil, errors.New("empty LZO1X input")
	}
	if maxOut <= 0 {
		maxOut = maxDecompressSize
	}

	out := make([]byte, 0, min(maxOut, 4096))
	ip := 0
	inLen := len(in)

	// Optional LZO-RLE bitstream version header: first byte == 17 and len >= 5.
	var bitstreamVersion byte
	if inLen >= 5 && in[0] == 17 {
		bitstreamVersion = in[1]
		ip = 2
	}

	appendLiterals := func(n int) error {
		if ip+n > inLen {
			return errors.New("LZO1X input overrun in literals")
		}
		if len(out)+n > maxOut {
			return errors.New("LZO1X output overrun in literals")
		}
		out = append(out, in[ip:ip+n]...)
		ip += n
		return nil
	}

	copyMatch := func(dist, length int) error {
		if dist <= 0 || dist > len(out) {
			return errors.New("LZO1X lookbehind overrun")
		}
		if len(out)+length > maxOut {
			return errors.New("LZO1X output overrun in match")
		}
		start := len(out) - dist
		// Byte-by-byte copy handles overlapping matches (dist < length) identically to LZO.
		for i := 0; i < length; i++ {
			out = append(out, out[start+i])
		}
		return nil
	}

	readExtLen := func(base int) (int, error) {
		n := 0
		for {
			if ip >= inLen {
				return 0, errors.New("LZO1X input overrun in extended length")
			}
			b := in[ip]
			ip++
			if b != 0 {
				n += base + int(b)
				return n, nil
			}
			n += 255
			if n > maxOut {
				return 0, errors.New("LZO1X extended length overflow")
			}
		}
	}

	var t int
	var state int
	needMatch := false
	afterFirstLiteral := false

	// Initial literal run when first opcode > 17.
	if ip < inLen && in[ip] > 17 {
		t = int(in[ip]) - 17
		ip++
		if t < 4 {
			if err := appendLiterals(t); err != nil {
				return nil, err
			}
			if ip >= inLen {
				return nil, errors.New("LZO1X input overrun after initial short literal")
			}
			t = int(in[ip])
			ip++
			needMatch = true
		} else {
			if err := appendLiterals(t); err != nil {
				return nil, err
			}
			afterFirstLiteral = true
		}
	}

	for {
		if !needMatch && !afterFirstLiteral {
			if ip >= inLen {
				return nil, errors.New("LZO1X unexpected end of input")
			}
			t = int(in[ip])
			ip++
			if t >= 16 {
				needMatch = true
			} else {
				// Literal run of length t+3 (or extended when t == 0).
				if t == 0 {
					ext, err := readExtLen(15)
					if err != nil {
						return nil, err
					}
					t = ext
				}
				if err := appendLiterals(t + 3); err != nil {
					return nil, err
				}
				afterFirstLiteral = true
			}
		}

		if afterFirstLiteral {
			afterFirstLiteral = false
			if ip >= inLen {
				return nil, errors.New("LZO1X input overrun after literal run")
			}
			t = int(in[ip])
			ip++
			if t >= 16 {
				needMatch = true
			} else {
				// M1 match following a literal run: length 3, offset > M2_MAX_OFFSET (0x0800).
				if ip >= inLen {
					return nil, errors.New("LZO1X input overrun in M1-after-literal")
				}
				dist := 1 + 0x0800 + (t >> 2) + (int(in[ip]) << 2)
				ip++
				if err := copyMatch(dist, 3); err != nil {
					return nil, err
				}
				state = t & 3
				if state == 0 {
					continue
				}
				if err := appendLiterals(state); err != nil {
					return nil, err
				}
				if ip >= inLen {
					return nil, errors.New("LZO1X input overrun after M1 literals")
				}
				t = int(in[ip])
				ip++
				needMatch = true
			}
		}

		// Match loop: stays in match mode while trailing literal count state != 0.
		for needMatch {
			var dist, matchLen int
			switch {
			case t >= 64: // M2 match: length 3..8, distance 1..2048
				if ip >= inLen {
					return nil, errors.New("LZO1X input overrun in M2")
				}
				dist = 1 + ((t >> 2) & 7) + (int(in[ip]) << 3)
				ip++
				matchLen = (t >> 5) + 1
				state = t & 3

			case t >= 32: // M3 match: length 3..33+, distance 1..16384
				m := t & 31
				if m == 0 {
					ext, err := readExtLen(31)
					if err != nil {
						return nil, err
					}
					m = ext
				}
				if ip+2 > inLen {
					return nil, errors.New("LZO1X input overrun in M3")
				}
				next16 := int(binary.LittleEndian.Uint16(in[ip : ip+2]))
				ip += 2
				dist = 1 + (next16 >> 2)
				matchLen = m + 2
				state = next16 & 3

			case t >= 16: // M4 match (or EOF marker when dist == 0)
				dist = (t & 8) << 11
				m := t & 7
				if m == 0 {
					ext, err := readExtLen(7)
					if err != nil {
						return nil, err
					}
					m = ext
				}
				if ip+2 > inLen {
					return nil, errors.New("LZO1X input overrun in M4")
				}
				next16 := int(binary.LittleEndian.Uint16(in[ip : ip+2]))
				ip += 2
				dist += next16 >> 2
				state = next16 & 3
				if dist == 0 {
					// Standard LZO1X EOF marker: m == 1 (opcode 0x11 0x00 0x00).
					if m != 1 {
						return nil, fmt.Errorf("LZO1X invalid EOF marker (m=%d)", m)
					}
					return out, nil
				}
				dist += 0x4000
				matchLen = m + 2

			default: // t < 16: M1 match (length 2, distance 1..1024) or LZO-RLE zero run
				if bitstreamVersion == 1 && t == 0 {
					// LZO-RLE zero run extension (Linux 5.1+).
					zlen, err := readExtLen(0)
					if err != nil {
						return nil, err
					}
					zlen += 4
					if len(out)+zlen > maxOut {
						return nil, errors.New("LZO1X output overrun in RLE zeros")
					}
					out = append(out, make([]byte, zlen)...)
					if ip >= inLen {
						return nil, errors.New("LZO1X input overrun after RLE zeros")
					}
					t = int(in[ip])
					ip++
					continue
				}
				if ip >= inLen {
					return nil, errors.New("LZO1X input overrun in M1")
				}
				dist = 1 + (t >> 2) + (int(in[ip]) << 2)
				ip++
				matchLen = 2
				state = t & 3
			}

			if err := copyMatch(dist, matchLen); err != nil {
				return nil, err
			}
			if state == 0 {
				needMatch = false
				break
			}
			if err := appendLiterals(state); err != nil {
				return nil, err
			}
			if ip >= inLen {
				return nil, errors.New("LZO1X input overrun after match literals")
			}
			t = int(in[ip])
			ip++
		}
	}
}
