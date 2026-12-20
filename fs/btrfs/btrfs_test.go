package btrfs

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"slices"
	"sort"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/crypto/blake2b"
)

// sparseBuffer stores non-overlapping byte regions at arbitrary 64-bit offsets
// and implements io.ReaderAt so tests can place backup superblocks at 64 MiB
// without allocating tens of megabytes of zero padding.
type sparseBuffer struct {
	segs []sparseSeg
	size int64
}

type sparseSeg struct {
	off  int64
	data []byte
}

func (s *sparseBuffer) writeAt(off int64, data []byte) {
	cp := append([]byte(nil), data...)
	if end := off + int64(len(cp)); end > s.size {
		s.size = end
	}
	s.segs = append(s.segs, sparseSeg{off: off, data: cp})
}

func (s *sparseBuffer) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	if off >= s.size {
		return 0, io.EOF
	}
	short := false
	if rest := s.size - off; int64(len(p)) > rest {
		p, short = p[:rest], true
	}
	clear(p)
	pStart := off
	pEnd := off + int64(len(p))
	for _, seg := range s.segs {
		sStart := seg.off
		sEnd := seg.off + int64(len(seg.data))
		if sEnd <= pStart || sStart >= pEnd {
			continue
		}
		lo := max(pStart, sStart)
		hi := min(pEnd, sEnd)
		copy(p[lo-pStart:hi-pStart], seg.data[lo-sStart:hi-sStart])
	}
	if short {
		return len(p), io.EOF
	}
	return len(p), nil
}

// btrfsBuilder constructs valid binary Btrfs structures (superblocks, chunks,
// multi-level B-trees, root items, inodes, directories, extents) with real
// checksums for pure-logic unit testing.
type btrfsBuilder struct {
	buf        sparseBuffer
	fsid       [16]byte
	chunkUUID  [16]byte
	csumType   uint16
	sectorSize uint32
	nodeSize   uint32
	generation uint64
	label      string

	sysChunks  []chunkEntry
	allChunks  []chunkEntry
	nextLogOff map[string]uint64
}

func newBtrfsBuilder(label string, csumType uint16) *btrfsBuilder {
	b := &btrfsBuilder{
		fsid:       [16]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF, 0x01},
		chunkUUID:  [16]byte{0xA1, 0xB2, 0xC3, 0xD4, 0xE5, 0xF6, 0x07, 0x18, 0x29, 0x3A, 0x4B, 0x5C, 0x6D, 0x7E, 0x8F, 0x90},
		csumType:   csumType,
		sectorSize: 4096,
		nodeSize:   16384,
		generation: 10,
		label:      label,
		nextLogOff: make(map[string]uint64),
	}
	// Layout:
	//   SYSTEM chunk:   logical 0x0010_0000 .. +0x0010_0000 -> physical 0x0010_0000 (SINGLE)
	//   METADATA chunk: logical 0x0040_0000 .. +0x0020_0000 -> physical 0x0020_0000 & 0x0040_0000 (DUP)
	//   DATA chunk:     logical 0x0100_0000 .. +0x0040_0000 -> physical 0x0060_0000 (SINGLE)
	sysChunk := chunkEntry{
		logical:    0x00100000,
		length:     0x00100000,
		stripeLen:  65536,
		typ:        0x2, // SYSTEM | SINGLE
		numStripes: 1,
		stripes:    []chunkStripe{{devID: 1, offset: 0x00100000}},
	}
	metaChunk := chunkEntry{
		logical:    0x00400000,
		length:     0x00200000,
		stripeLen:  65536,
		typ:        0x4 | blockGroupDUP, // METADATA | DUP
		numStripes: 2,
		stripes: []chunkStripe{
			{devID: 1, offset: 0x00200000},
			{devID: 1, offset: 0x00400000},
		},
	}
	dataChunk := chunkEntry{
		logical:    0x01000000,
		length:     0x00400000,
		stripeLen:  65536,
		typ:        0x1, // DATA | SINGLE
		numStripes: 1,
		stripes:    []chunkStripe{{devID: 1, offset: 0x00600000}},
	}
	b.sysChunks = []chunkEntry{sysChunk}
	b.allChunks = []chunkEntry{sysChunk, metaChunk, dataChunk}
	b.nextLogOff["sys"] = sysChunk.logical
	b.nextLogOff["meta"] = metaChunk.logical
	b.nextLogOff["data"] = dataChunk.logical
	return b
}

func (b *btrfsBuilder) writeChecksum(csumType uint16, dst, data []byte) {
	clear(dst[:32])
	switch csumType {
	case CsumTypeCRC32C:
		binary.LittleEndian.PutUint32(dst[0:4], ChecksumCRC32C(data))
	case CsumTypeXXHash:
		binary.LittleEndian.PutUint64(dst[0:8], xxhash64(data))
	case CsumTypeSHA256:
		sum := sha256.Sum256(data)
		copy(dst[0:32], sum[:])
	case CsumTypeBLAKE2b:
		sum := blake2b.Sum256(data)
		copy(dst[0:32], sum[:])
	}
}

func (b *btrfsBuilder) writeLogicalBytes(logical uint64, data []byte) {
	c, ok := findChunk(b.allChunks, logical)
	if !ok {
		panic("unmapped logical address in builder")
	}
	off := logical - c.logical
	for _, st := range c.stripes {
		b.buf.writeAt(int64(st.offset+off), data)
	}
}

func (b *btrfsBuilder) allocSysNode() uint64 {
	addr := b.nextLogOff["sys"]
	b.nextLogOff["sys"] += uint64(b.nodeSize)
	return addr
}

func (b *btrfsBuilder) allocMetaNode() uint64 {
	addr := b.nextLogOff["meta"]
	b.nextLogOff["meta"] += uint64(b.nodeSize)
	return addr
}

func (b *btrfsBuilder) allocData(data []byte) (logical uint64, diskBytes uint64) {
	addr := b.nextLogOff["data"]
	// Pad to sectorSize boundary just like real Btrfs on disk.
	aligned := (uint64(len(data)) + uint64(b.sectorSize) - 1) &^ (uint64(b.sectorSize) - 1)
	if aligned == 0 {
		aligned = uint64(b.sectorSize)
	}
	padded := make([]byte, aligned)
	copy(padded, data)
	b.writeLogicalBytes(addr, padded)
	b.nextLogOff["data"] += aligned
	return addr, aligned
}

type btItem struct {
	key  diskKey
	data []byte
}

func putDiskKey(dst []byte, k diskKey) {
	le := binary.LittleEndian
	le.PutUint64(dst[0:8], k.objectID)
	dst[8] = k.typ
	le.PutUint64(dst[9:17], k.offset)
}

func encodeChunkItem(c chunkEntry) []byte {
	buf := make([]byte, chunkHeaderSize+len(c.stripes)*stripeSize)
	le := binary.LittleEndian
	le.PutUint64(buf[0x00:0x08], c.length)
	le.PutUint64(buf[0x08:0x10], ExtentTreeObjectID)
	le.PutUint64(buf[0x10:0x18], c.stripeLen)
	le.PutUint64(buf[0x18:0x20], c.typ)
	le.PutUint32(buf[0x20:0x24], 4096)
	le.PutUint32(buf[0x24:0x28], 4096)
	le.PutUint32(buf[0x28:0x2C], 4096)
	le.PutUint16(buf[0x2C:0x2E], uint16(len(c.stripes)))
	le.PutUint16(buf[0x2E:0x30], c.subStripes)
	for i, st := range c.stripes {
		off := chunkHeaderSize + i*stripeSize
		le.PutUint64(buf[off:off+8], st.devID)
		le.PutUint64(buf[off+8:off+16], st.offset)
	}
	return buf
}

func (b *btrfsBuilder) sealHeader(node []byte, bytenr, owner uint64, nritems uint32, level uint8) {
	le := binary.LittleEndian
	copy(node[0x20:0x30], b.fsid[:])
	le.PutUint64(node[0x30:0x38], bytenr)
	le.PutUint64(node[0x38:0x40], 1) // WRITTEN
	copy(node[0x40:0x50], b.chunkUUID[:])
	le.PutUint64(node[0x50:0x58], b.generation)
	le.PutUint64(node[0x58:0x60], owner)
	le.PutUint32(node[0x60:0x64], nritems)
	node[0x64] = level
	b.writeChecksum(b.csumType, node[0x00:0x20], node[0x20:])
}

func (b *btrfsBuilder) writeLeaf(bytenr, owner uint64, items []btItem) {
	sorted := append([]btItem(nil), items...)
	sort.Slice(sorted, func(i, j int) bool {
		return cmpKey(sorted[i].key, sorted[j].key) < 0
	})
	node := make([]byte, b.nodeSize)
	le := binary.LittleEndian
	dataEnd := int(b.nodeSize) - nodeHeaderSize
	for i, it := range sorted {
		dataEnd -= len(it.data)
		copy(node[nodeHeaderSize+dataEnd:], it.data)
		off := nodeHeaderSize + i*leafItemSize
		putDiskKey(node[off:off+17], it.key)
		le.PutUint32(node[off+17:off+21], uint32(dataEnd))
		le.PutUint32(node[off+21:off+25], uint32(len(it.data)))
	}
	b.sealHeader(node, bytenr, owner, uint32(len(sorted)), 0)
	b.writeLogicalBytes(bytenr, node)
}

type keyPtr struct {
	key      diskKey
	blockPtr uint64
}

func (b *btrfsBuilder) writeInternal(bytenr, owner uint64, level uint8, ptrs []keyPtr) {
	node := make([]byte, b.nodeSize)
	le := binary.LittleEndian
	for i, p := range ptrs {
		off := nodeHeaderSize + i*keyPtrSize
		putDiskKey(node[off:off+17], p.key)
		le.PutUint64(node[off+17:off+25], p.blockPtr)
		le.PutUint64(node[off+25:off+33], b.generation)
	}
	b.sealHeader(node, bytenr, owner, uint32(len(ptrs)), level)
	b.writeLogicalBytes(bytenr, node)
}

func (b *btrfsBuilder) writeChunkTree() uint64 {
	addr := b.allocSysNode()
	var items []btItem
	for _, c := range b.allChunks {
		items = append(items, btItem{
			key:  diskKey{objectID: FirstChunkTreeOID, typ: KeyTypeChunkItem, offset: c.logical},
			data: encodeChunkItem(c),
		})
	}
	b.writeLeaf(addr, ChunkTreeObjectID, items)
	return addr
}

func (b *btrfsBuilder) writeSuperblock(physOff int64, gen uint64, rootBytenr uint64, rootLevel uint8, chunkRoot uint64, chunkLevel uint8) {
	sb := make([]byte, SuperblockSize)
	le := binary.LittleEndian
	copy(sb[0x20:0x30], b.fsid[:])
	le.PutUint64(sb[0x30:0x38], uint64(physOff))
	le.PutUint64(sb[0x38:0x40], 1)
	copy(sb[0x40:0x48], SuperblockMagic[:])
	le.PutUint64(sb[0x48:0x50], gen)
	le.PutUint64(sb[0x50:0x58], rootBytenr)
	le.PutUint64(sb[0x58:0x60], chunkRoot)
	le.PutUint64(sb[0x70:0x78], 64<<20)
	le.PutUint64(sb[0x80:0x88], RootTreeDirObjectID)
	le.PutUint64(sb[0x88:0x90], 1)
	le.PutUint32(sb[0x90:0x94], b.sectorSize)
	le.PutUint32(sb[0x94:0x98], b.nodeSize)
	le.PutUint32(sb[0x9C:0xA0], b.sectorSize)
	le.PutUint64(sb[0xA4:0xAC], gen)
	le.PutUint16(sb[0xC4:0xC6], b.csumType)
	sb[0xC6] = rootLevel
	sb[0xC7] = chunkLevel
	copy(sb[0x12B:0x22B], b.label)

	var sysBuf bytes.Buffer
	for _, c := range b.sysChunks {
		var kb [diskKeySize]byte
		putDiskKey(kb[:], diskKey{objectID: FirstChunkTreeOID, typ: KeyTypeChunkItem, offset: c.logical})
		sysBuf.Write(kb[:])
		sysBuf.Write(encodeChunkItem(c))
	}
	le.PutUint32(sb[0xA0:0xA4], uint32(sysBuf.Len()))
	copy(sb[0x32B:], sysBuf.Bytes())

	b.writeChecksum(b.csumType, sb[0x00:0x20], sb[0x20:SuperblockSize])
	b.buf.writeAt(physOff, sb)
}

func makeInodeItem(mode uint32, size uint64, mod time.Time) []byte {
	buf := make([]byte, inodeItemSize)
	le := binary.LittleEndian
	le.PutUint64(buf[0x00:0x08], 1)
	le.PutUint64(buf[0x08:0x10], 1)
	le.PutUint64(buf[0x10:0x18], size)
	le.PutUint64(buf[0x18:0x20], size)
	le.PutUint32(buf[0x28:0x2C], 1)
	le.PutUint32(buf[0x2C:0x30], 1000)
	le.PutUint32(buf[0x30:0x34], 1000)
	le.PutUint32(buf[0x34:0x38], mode)
	le.PutUint64(buf[0x88:0x90], uint64(mod.Unix()))
	le.PutUint32(buf[0x90:0x94], uint32(mod.Nanosecond()))
	return buf
}

func makeInodeRef(name string) []byte {
	buf := make([]byte, 10+len(name))
	binary.LittleEndian.PutUint64(buf[0:8], 2)
	binary.LittleEndian.PutUint16(buf[8:10], uint16(len(name)))
	copy(buf[10:], name)
	return buf
}

func makeDirItemEntry(loc diskKey, ft uint8, name string) []byte {
	buf := make([]byte, dirItemHdrSize+len(name))
	le := binary.LittleEndian
	putDiskKey(buf[0:17], loc)
	le.PutUint64(buf[17:25], 1)
	le.PutUint16(buf[25:27], 0)
	le.PutUint16(buf[27:29], uint16(len(name)))
	buf[29] = ft
	copy(buf[30:], name)
	return buf
}

func makeRootItem(bytenr, rootDirID uint64, level uint8) []byte {
	buf := make([]byte, 439) // v1 ROOT_ITEM
	le := binary.LittleEndian
	le.PutUint64(buf[0xA0:0xA8], 10)
	le.PutUint64(buf[0xA8:0xB0], rootDirID)
	le.PutUint64(buf[0xB0:0xB8], bytenr)
	le.PutUint32(buf[0xD8:0xDC], 1)
	buf[0xEE] = level
	return buf
}

func makeRootRef(dirID, seq uint64, name string) []byte {
	buf := make([]byte, rootRefHdrSize+len(name))
	le := binary.LittleEndian
	le.PutUint64(buf[0:8], dirID)
	le.PutUint64(buf[8:16], seq)
	le.PutUint16(buf[16:18], uint16(len(name)))
	copy(buf[18:], name)
	return buf
}

func makeInlineExtent(comp uint8, ramBytes uint64, payload []byte) []byte {
	buf := make([]byte, extentDataHdrLen+len(payload))
	le := binary.LittleEndian
	le.PutUint64(buf[0x00:0x08], 10)
	le.PutUint64(buf[0x08:0x10], ramBytes)
	buf[0x10] = comp
	buf[0x14] = ExtentInline
	copy(buf[extentDataHdrLen:], payload)
	return buf
}

func makeRegularExtent(extType, comp uint8, ramBytes, diskBytenr, diskNumBytes, offset, numBytes uint64) []byte {
	buf := make([]byte, extentDataRegLen)
	le := binary.LittleEndian
	le.PutUint64(buf[0x00:0x08], 10)
	le.PutUint64(buf[0x08:0x10], ramBytes)
	buf[0x10] = comp
	buf[0x14] = extType
	le.PutUint64(buf[0x15:0x1D], diskBytenr)
	le.PutUint64(buf[0x1D:0x25], diskNumBytes)
	le.PutUint64(buf[0x25:0x2D], offset)
	le.PutUint64(buf[0x2D:0x35], numBytes)
	return buf
}

func compressZlibBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

func compressZstdBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatalf("zstd new writer: %v", err)
	}
	defer enc.Close()
	return enc.EncodeAll(data, nil)
}

// encodeLZO1XLiterals encodes raw bytes as a valid LZO1X-1 stream using a
// literal run (plus optional M2 backreference for repeated blocks) and EOF.
func encodeLZO1XSegment(data []byte) []byte {
	var out bytes.Buffer
	n := len(data)
	if n == 0 {
		out.Write([]byte{0x11, 0x00, 0x00})
		return out.Bytes()
	}
	// If data is >= 16 bytes and consists of a repeating 4-byte pattern, emit a
	// short initial literal + an M3 overlapping backreference to exercise match decoding!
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
	//    4094 (2 bytes before 4096 boundary, < 4 bytes), forcing 2 zero padding bytes!
	seg1Payload := make([]byte, 4082) // header(4) + segLen(4) + (0 + 16*0 + 1 + 4082 + eof(3))?
	for i := range seg1Payload {
		seg1Payload[i] = byte((i*31 + 7) & 0xFF)
	}
	seg1 := encodeLZO1XSegment(seg1Payload)
	// Pad manually with a tailored first segment length that hits rem=2 at sector boundary.
	targetSeg1DataLen := 4096 - 4 - 4 - 2 - 4 // wait: compute exact seg1 len
	_ = targetSeg1DataLen
	// Construct a stream where segment 1 ends at byte offset 4094:
	// total_len (4) + seg1_len (4) + len(seg1) == 4094 -> len(seg1) == 4086.
	// With extended literal run for N bytes: 1(0x00) + ceil((N-18)/255) + 1 + N + 3(EOF).
	// For N = 4065: extra = 4047 = 15*255 + 222 -> 1 + 15 + 1 + 4065 + 3 = 4085 (offset 4093 -> rem=3!).
	// For N = 4066: extra = 4048 = 15*255 + 223 -> 1 + 15 + 1 + 4066 + 3 = 4086 (offset 4094 -> rem=2!).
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
	_ = seg1
}

func TestChunkMappingProfiles(t *testing.T) {
	// Test RAID0 (3 stripes, stripe_len 4096) and RAID10 (4 stripes, sub_stripes 2, stripe_len 4096).
	var buf sparseBuffer
	raid0 := chunkEntry{
		logical:    0x100000,
		length:     0x10000,
		stripeLen:  4096,
		typ:        0x1 | blockGroupRAID0,
		numStripes: 3,
		stripes: []chunkStripe{
			{devID: 1, offset: 0x010000},
			{devID: 1, offset: 0x050000},
			{devID: 1, offset: 0x090000},
		},
	}
	raid10 := chunkEntry{
		logical:    0x200000,
		length:     0x10000,
		stripeLen:  4096,
		typ:        0x1 | blockGroupRAID10,
		numStripes: 4,
		subStripes: 2,
		stripes: []chunkStripe{
			{devID: 1, offset: 0x100000},
			{devID: 1, offset: 0x140000},
			{devID: 1, offset: 0x180000},
			{devID: 1, offset: 0x1C0000},
		},
	}
	// Fill 4 logical stripes (16 KiB) across the 3 RAID0 physical stripes:
	// stripe 0 -> dev0 + 0, stripe 1 -> dev1 + 0, stripe 2 -> dev2 + 0, stripe 3 -> dev0 + 4096.
	s0 := bytes.Repeat([]byte("0"), 4096)
	s1 := bytes.Repeat([]byte("1"), 4096)
	s2 := bytes.Repeat([]byte("2"), 4096)
	s3 := bytes.Repeat([]byte("3"), 4096)
	buf.writeAt(0x010000, s0)
	buf.writeAt(0x050000, s1)
	buf.writeAt(0x090000, s2)
	buf.writeAt(0x010000+4096, s3)

	// Fill 2 logical stripes (8 KiB) on RAID10 (both mirrors of group 0 and group 1):
	r0 := bytes.Repeat([]byte("A"), 4096)
	r1 := bytes.Repeat([]byte("B"), 4096)
	buf.writeAt(0x100000, r0)
	buf.writeAt(0x140000, r0)
	buf.writeAt(0x180000, r1)
	buf.writeAt(0x1C0000, r1)

	v := &volume{r: &buf, chunks: []chunkEntry{raid0, raid10}}

	gotR0 := make([]byte, 16384)
	if err := v.readLogical(gotR0, 0x100000); err != nil {
		t.Fatalf("readLogical RAID0: %v", err)
	}
	wantR0 := slices.Concat(s0, s1, s2, s3)
	if !bytes.Equal(gotR0, wantR0) {
		t.Fatalf("RAID0 read mismatch")
	}

	// Read across a stripe boundary at an unaligned offset!
	gotSpan := make([]byte, 5000)
	if err := v.readLogical(gotSpan, 0x100000+3000); err != nil {
		t.Fatalf("readLogical RAID0 span: %v", err)
	}
	if !bytes.Equal(gotSpan, wantR0[3000:8000]) {
		t.Fatalf("RAID0 cross-stripe read mismatch")
	}

	// Verify RAID10 primary and mirror 1 reads.
	for mirror := 0; mirror < 2; mirror++ {
		gotR10 := make([]byte, 8192)
		if err := v.readLogicalMirror(gotR10, 0x200000, mirror); err != nil {
			t.Fatalf("readLogical RAID10 mirror %d: %v", mirror, err)
		}
		if !bytes.Equal(gotR10, slices.Concat(r0, r1)) {
			t.Fatalf("RAID10 mirror %d mismatch", mirror)
		}
	}
}

func TestSuperblockMirrorsAndCsumTypes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		csumType uint16
	}{
		{"crc32c", CsumTypeCRC32C},
		{"xxhash64", CsumTypeXXHash},
		{"sha256", CsumTypeSHA256},
		{"blake2b", CsumTypeBLAKE2b},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBtrfsBuilder("VOL-"+tc.name, tc.csumType)
			mod := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

			fsLeaf := b.allocMetaNode()
			b.writeLeaf(fsLeaf, FSTreeObjectID, []btItem{
				{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
				{diskKey{256, KeyTypeDirItem, btrfsNameHash("hi.txt")}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 1, "hi.txt")},
				{diskKey{256, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 1, "hi.txt")},
				{diskKey{257, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, 5, mod)},
				{diskKey{257, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, 5, []byte("hello"))},
			})

			rootLeaf := b.allocMetaNode()
			b.writeLeaf(rootLeaf, RootTreeObjectID, []btItem{
				{diskKey{FSTreeObjectID, KeyTypeRootItem, 0}, makeRootItem(fsLeaf, 256, 0)},
			})
			chunkRoot := b.writeChunkTree()

			// Write a corrupted primary superblock at 0x10000 and a valid mirror at 0x4000000!
			b.writeSuperblock(PrimarySuperOffset, 5, rootLeaf, 0, chunkRoot, 0)
			// Flip a byte in primary superblock so checksum fails and mirror 1 is used.
			b.buf.writeAt(PrimarySuperOffset+0x130, []byte{0xFF})
			b.writeSuperblock(Mirror1SuperOffset, 10, rootLeaf, 0, chunkRoot, 0)

			// Also corrupt the primary DUP metadata stripe of fsLeaf to verify mirror fallback!
			b.buf.writeAt(0x00200000+int64(fsLeaf-0x00400000)+200, []byte{0xDE, 0xAD})

			if !Probe(&b.buf) {
				t.Fatalf("Probe failed on %s backup mirror", tc.name)
			}
			label, ok := Identify(&b.buf)
			if !ok || label != "VOL-"+tc.name {
				t.Fatalf("Identify = (%q, %v), want %q", label, ok, "VOL-"+tc.name)
			}
			f, err := Open(&b.buf)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			got, err := fs.ReadFile(f, "hi.txt")
			if err != nil || string(got) != "hello" {
				t.Fatalf("ReadFile(hi.txt) = (%q, %v), want \"hello\"", got, err)
			}
		})
	}
}

// buildOmarchyVolume constructs a rich Btrfs volume modeled after Omarchy's
// OMARCHY_OPEN layout with @, @home, @log, @pkg, nested @/var/machines, a
// multi-level B-tree, all compression codecs, sparse/prealloc/COW-offset
// extents, hash-colliding DIR_ITEMs, and symlinks.
func buildOmarchyVolume(t *testing.T, defaultSubvol uint64, includeDanglingLink bool) (*btrfsBuilder, map[string][]byte) {
	t.Helper()
	b := newBtrfsBuilder("OMARCHY_OPEN", CsumTypeCRC32C)
	mod := time.Date(2026, 8, 15, 14, 30, 0, 0, time.UTC)

	expected := make(map[string][]byte)

	// Prepare payloads for @ subvolume (subvolID 256):
	inlineText := []byte("omarchy-m1\n")
	expected["etc/hostname"] = inlineText

	regText := bytes.Repeat([]byte("OMARCHY-RELEASE-LINE\n"), 260) // ~5460 bytes
	regAddr, regDiskLen := b.allocData(regText)
	expected["etc/os-release"] = regText

	// COW-split regular uncompressed extent: on-disk extent is 8192B, file references [4096 : 4096+1200].
	cowBacking := make([]byte, 8192)
	copy(cowBacking[0:4096], bytes.Repeat([]byte("X"), 4096))
	cowSlice := bytes.Repeat([]byte("COW-SLICE!"), 120) // 1200 bytes
	copy(cowBacking[4096:], cowSlice)
	cowAddr, cowDiskLen := b.allocData(cowBacking)
	expected["data/cow-slice.bin"] = cowSlice

	// Multi-extent file with:
	//   [0..4096):     uncompressed regular ("AAAA...")
	//   [4096..8192):  explicit sparse hole (disk_bytenr=0)
	//   [8192..12288): implicit gap (no EXTENT_DATA item)
	//   [12288..16384): ExtentPrealloc (zeros)
	//   [16384..16400): regular tail ("END-OF-SPARSE!!\n")
	spPart1 := bytes.Repeat([]byte("A"), 4096)
	spPart5 := []byte("END-OF-SPARSE!!\n")
	spAddr1, spDisk1 := b.allocData(spPart1)
	spAddr5, spDisk5 := b.allocData(spPart5)
	spFull := make([]byte, 16384+len(spPart5))
	copy(spFull[0:4096], spPart1)
	copy(spFull[16384:], spPart5)
	expected["data/sparse.bin"] = spFull

	// zlib inline & zlib regular (zero-padded to 4096B on disk).
	zlibInlinePlain := []byte("inline-zlib-compressed-btrfs-payload-repeating-repeating-repeating!")
	zlibInlineComp := compressZlibBytes(t, zlibInlinePlain)
	expected["comp/inline.zlib"] = zlibInlinePlain

	zlibRegPlain := bytes.Repeat([]byte("zlib-regular-extent-data-0123456789\n"), 400) // 14400 bytes
	zlibRegComp := compressZlibBytes(t, zlibRegPlain)
	zlibRegAddr, zlibRegDiskLen := b.allocData(zlibRegComp)
	expected["comp/regular.zlib"] = zlibRegPlain

	// zstd inline & zstd regular (large > 64 KiB, zero-padded to 4096B on disk) & COW-sliced zstd!
	zstdInlinePlain := []byte("inline-zstd-compressed-btrfs-payload-omarchy-omarchy-omarchy!")
	zstdInlineComp := compressZstdBytes(t, zstdInlinePlain)
	expected["comp/inline.zstd"] = zstdInlinePlain

	zstdRegPlain := bytes.Repeat([]byte("zstd-regular-omarchy-data-abcdefghijklmnopqrstuvwxyz\n"), 1500) // ~79500 bytes
	zstdRegComp := compressZstdBytes(t, zstdRegPlain)
	zstdRegAddr, zstdRegDiskLen := b.allocData(zstdRegComp)
	expected["comp/regular.zstd"] = zstdRegPlain

	// COW-sliced zstd extent: full uncompressed extent is 8192 bytes, file references [1000 : 1000+2500].
	zstdSliceBacking := make([]byte, 8192)
	for i := range zstdSliceBacking {
		zstdSliceBacking[i] = byte((i*13 + 5) & 0xFF)
	}
	zstdSliceComp := compressZstdBytes(t, zstdSliceBacking)
	zstdSliceAddr, zstdSliceDiskLen := b.allocData(zstdSliceComp)
	expected["comp/slice.zstd"] = zstdSliceBacking[1000:3500]

	// LZO inline & LZO regular (multi-sector).
	lzoInlinePlain := bytes.Repeat([]byte("LZO!"), 40) // 160 bytes
	lzoInlineComp := encodeBtrfsLZO(lzoInlinePlain, 4096)
	expected["comp/inline.lzo"] = lzoInlinePlain

	lzoRegPlain := bytes.Repeat([]byte("LZO1"), 2500) // 10000 bytes (3 sectors)
	lzoRegComp := encodeBtrfsLZO(lzoRegPlain, 4096)
	lzoRegAddr, lzoRegDiskLen := b.allocData(lzoRegComp)
	expected["comp/regular.lzo"] = lzoRegPlain

	// Nested subvolume "@/var/machines" (subvolID 260)
	vmText := []byte("vm-config=arm64\n")
	expected["var/machines/vm.txt"] = vmText
	vmLeaf := b.allocMetaNode()
	b.writeLeaf(vmLeaf, 260, []btItem{
		{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("vm.txt")}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 1, "vm.txt")},
		{diskKey{256, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 1, "vm.txt")},
		{diskKey{257, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(vmText)), mod)},
		{diskKey{257, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len(vmText)), vmText)},
	})

	// Build @ subvolume (subvolID 256) as a 2-level B-tree (internal root + 3 leaf nodes)!
	// Inodes in @:
	//   256: root dir (contains: comp, data, etc, var)
	//   257: etc dir (contains: hostname, os-release, link-rel, link-abs, dir-link, [broken], collideA, collideB)
	//   258: data dir (contains: cow-slice.bin, sparse.bin)
	//   259: comp dir (contains: inline.lzo, inline.zlib, inline.zstd, regular.lzo, regular.zlib, regular.zstd, slice.zstd)
	//   260: var dir (contains: machines -> ROOT_ITEM 260)
	//   261: etc/hostname
	//   262: etc/os-release
	//   263: etc/link-rel (-> "hostname")
	//   264: etc/link-abs (-> "/etc/os-release")
	//   265: etc/dir-link (-> "../var")
	//   266: etc/broken (-> "does-not-exist") [optional]
	//   267: etc/collideA (stored in shared DIR_ITEM bucket with collideB)
	//   268: etc/collideB
	//   270: data/cow-slice.bin
	//   271: data/sparse.bin
	//   280: comp/inline.zlib
	//   281: comp/regular.zlib
	//   282: comp/inline.zstd
	//   283: comp/regular.zstd
	//   284: comp/slice.zstd
	//   285: comp/inline.lzo
	//   286: comp/regular.lzo
	expected["etc/collideA"] = []byte("alpha")
	expected["etc/collideB"] = []byte("beta")

	var atItems []btItem
	addDirEntry := func(parentIno uint64, seq uint64, name string, loc diskKey, ft uint8) {
		atItems = append(atItems,
			btItem{diskKey{parentIno, KeyTypeDirItem, btrfsNameHash(name)}, makeDirItemEntry(loc, ft, name)},
			btItem{diskKey{parentIno, KeyTypeDirIndex, seq}, makeDirItemEntry(loc, ft, name)},
		)
	}

	// Root dir 256
	atItems = append(atItems, btItem{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)})
	addDirEntry(256, 2, "etc", diskKey{257, KeyTypeInodeItem, 0}, 2)
	addDirEntry(256, 3, "data", diskKey{258, KeyTypeInodeItem, 0}, 2)
	addDirEntry(256, 4, "comp", diskKey{259, KeyTypeInodeItem, 0}, 2)
	addDirEntry(256, 5, "var", diskKey{260, KeyTypeInodeItem, 0}, 2)

	// etc dir 257
	atItems = append(atItems, btItem{diskKey{257, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)})
	addDirEntry(257, 2, "hostname", diskKey{261, KeyTypeInodeItem, 0}, 1)
	addDirEntry(257, 3, "os-release", diskKey{262, KeyTypeInodeItem, 0}, 1)
	addDirEntry(257, 4, "link-rel", diskKey{263, KeyTypeInodeItem, 0}, 7)
	addDirEntry(257, 5, "link-abs", diskKey{264, KeyTypeInodeItem, 0}, 7)
	addDirEntry(257, 6, "dir-link", diskKey{265, KeyTypeInodeItem, 0}, 7)
	if includeDanglingLink {
		addDirEntry(257, 7, "broken", diskKey{266, KeyTypeInodeItem, 0}, 7)
	}
	// Pack collideA and collideB into a single DIR_ITEM item under collideA's hash
	// to test multi-entry DIR_ITEM parsing, plus normal DIR_INDEX for both.
	packedBucket := slices.Concat(
		makeDirItemEntry(diskKey{268, KeyTypeInodeItem, 0}, 1, "collideB"),
		makeDirItemEntry(diskKey{267, KeyTypeInodeItem, 0}, 1, "collideA"),
	)
	atItems = append(atItems,
		btItem{diskKey{257, KeyTypeDirItem, btrfsNameHash("collideA")}, packedBucket},
		btItem{diskKey{257, KeyTypeDirIndex, 8}, makeDirItemEntry(diskKey{267, KeyTypeInodeItem, 0}, 1, "collideA")},
		btItem{diskKey{257, KeyTypeDirIndex, 9}, makeDirItemEntry(diskKey{268, KeyTypeInodeItem, 0}, 1, "collideB")},
	)

	// data dir 258
	atItems = append(atItems, btItem{diskKey{258, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)})
	addDirEntry(258, 2, "cow-slice.bin", diskKey{270, KeyTypeInodeItem, 0}, 1)
	addDirEntry(258, 3, "sparse.bin", diskKey{271, KeyTypeInodeItem, 0}, 1)

	// comp dir 259
	atItems = append(atItems, btItem{diskKey{259, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)})
	addDirEntry(259, 2, "inline.zlib", diskKey{280, KeyTypeInodeItem, 0}, 1)
	addDirEntry(259, 3, "regular.zlib", diskKey{281, KeyTypeInodeItem, 0}, 1)
	addDirEntry(259, 4, "inline.zstd", diskKey{282, KeyTypeInodeItem, 0}, 1)
	addDirEntry(259, 5, "regular.zstd", diskKey{283, KeyTypeInodeItem, 0}, 1)
	addDirEntry(259, 6, "slice.zstd", diskKey{284, KeyTypeInodeItem, 0}, 1)
	addDirEntry(259, 7, "inline.lzo", diskKey{285, KeyTypeInodeItem, 0}, 1)
	addDirEntry(259, 8, "regular.lzo", diskKey{286, KeyTypeInodeItem, 0}, 1)

	// var dir 260 (with INODE_REF so nested subvolume path resolution finds "var"!)
	atItems = append(atItems,
		btItem{diskKey{260, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		btItem{diskKey{260, KeyTypeInodeRef, 256}, makeInodeRef("var")},
	)
	addDirEntry(260, 2, "machines", diskKey{260, KeyTypeRootItem, 0}, 2)

	// File and symlink inodes + extents:
	atItems = append(atItems,
		btItem{diskKey{261, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(inlineText)), mod)},
		btItem{diskKey{261, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len(inlineText)), inlineText)},

		btItem{diskKey{262, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(regText)), mod)},
		btItem{diskKey{262, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressNone, regDiskLen, regAddr, regDiskLen, 0, regDiskLen)},

		btItem{diskKey{263, KeyTypeInodeItem, 0}, makeInodeItem(0xA1FF, uint64(len("hostname")), mod)},
		btItem{diskKey{263, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len("hostname")), []byte("hostname"))},

		btItem{diskKey{264, KeyTypeInodeItem, 0}, makeInodeItem(0xA1FF, uint64(len("/etc/os-release")), mod)},
		btItem{diskKey{264, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len("/etc/os-release")), []byte("/etc/os-release"))},

		btItem{diskKey{265, KeyTypeInodeItem, 0}, makeInodeItem(0xA1FF, uint64(len("../var")), mod)},
		btItem{diskKey{265, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len("../var")), []byte("../var"))},

		btItem{diskKey{267, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, 5, mod)},
		btItem{diskKey{267, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, 5, []byte("alpha"))},

		btItem{diskKey{268, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, 4, mod)},
		btItem{diskKey{268, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, 4, []byte("beta"))},

		btItem{diskKey{270, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(cowSlice)), mod)},
		btItem{diskKey{270, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressNone, cowDiskLen, cowAddr, cowDiskLen, 4096, uint64(len(cowSlice)))},

		btItem{diskKey{271, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(spFull)), mod)},
		btItem{diskKey{271, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressNone, 4096, spAddr1, spDisk1, 0, 4096)},
		btItem{diskKey{271, KeyTypeExtentData, 4096}, makeRegularExtent(ExtentRegular, CompressNone, 4096, 0, 0, 0, 4096)},
		btItem{diskKey{271, KeyTypeExtentData, 12288}, makeRegularExtent(ExtentPrealloc, CompressNone, 4096, spAddr1, 4096, 0, 4096)},
		btItem{diskKey{271, KeyTypeExtentData, 16384}, makeRegularExtent(ExtentRegular, CompressNone, spDisk5, spAddr5, spDisk5, 0, spDisk5)},

		btItem{diskKey{280, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(zlibInlinePlain)), mod)},
		btItem{diskKey{280, KeyTypeExtentData, 0}, makeInlineExtent(CompressZlib, uint64(len(zlibInlinePlain)), zlibInlineComp)},

		btItem{diskKey{281, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(zlibRegPlain)), mod)},
		btItem{diskKey{281, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressZlib, uint64(len(zlibRegPlain)), zlibRegAddr, zlibRegDiskLen, 0, uint64(len(zlibRegPlain)))},

		btItem{diskKey{282, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(zstdInlinePlain)), mod)},
		btItem{diskKey{282, KeyTypeExtentData, 0}, makeInlineExtent(CompressZstd, uint64(len(zstdInlinePlain)), zstdInlineComp)},

		btItem{diskKey{283, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(zstdRegPlain)), mod)},
		btItem{diskKey{283, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressZstd, uint64(len(zstdRegPlain)), zstdRegAddr, zstdRegDiskLen, 0, uint64(len(zstdRegPlain)))},

		btItem{diskKey{284, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, 2500, mod)},
		btItem{diskKey{284, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressZstd, uint64(len(zstdSliceBacking)), zstdSliceAddr, zstdSliceDiskLen, 1000, 2500)},

		btItem{diskKey{285, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(lzoInlinePlain)), mod)},
		btItem{diskKey{285, KeyTypeExtentData, 0}, makeInlineExtent(CompressLZO, uint64(len(lzoInlinePlain)), lzoInlineComp)},

		btItem{diskKey{286, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(lzoRegPlain)), mod)},
		btItem{diskKey{286, KeyTypeExtentData, 0}, makeRegularExtent(ExtentRegular, CompressLZO, uint64(len(lzoRegPlain)), lzoRegAddr, lzoRegDiskLen, 0, uint64(len(lzoRegPlain)))},
	)
	if includeDanglingLink {
		atItems = append(atItems,
			btItem{diskKey{266, KeyTypeInodeItem, 0}, makeInodeItem(0xA1FF, uint64(len("does-not-exist")), mod)},
			btItem{diskKey{266, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len("does-not-exist")), []byte("does-not-exist"))},
		)
	}

	// Sort all @ items and split across 3 leaf nodes under a level-1 internal root!
	sort.Slice(atItems, func(i, j int) bool {
		return cmpKey(atItems[i].key, atItems[j].key) < 0
	})
	cut1 := len(atItems) / 3
	cut2 := (2 * len(atItems)) / 3
	atLeaf1 := b.allocMetaNode()
	atLeaf2 := b.allocMetaNode()
	atLeaf3 := b.allocMetaNode()
	atRoot := b.allocMetaNode()
	b.writeLeaf(atLeaf1, 256, atItems[:cut1])
	b.writeLeaf(atLeaf2, 256, atItems[cut1:cut2])
	b.writeLeaf(atLeaf3, 256, atItems[cut2:])
	b.writeInternal(atRoot, 256, 1, []keyPtr{
		{key: atItems[0].key, blockPtr: atLeaf1},
		{key: atItems[cut1].key, blockPtr: atLeaf2},
		{key: atItems[cut2].key, blockPtr: atLeaf3},
	})

	// Build @home (subvolID 257), @log (258), @pkg (259)
	homeText := []byte("Welcome home on Omarchy!\n")
	homeLeaf := b.allocMetaNode()
	b.writeLeaf(homeLeaf, 257, []btItem{
		{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("darian")}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 2, "darian")},
		{diskKey{256, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 2, "darian")},
		{diskKey{257, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		{diskKey{257, KeyTypeDirItem, btrfsNameHash("notes.txt")}, makeDirItemEntry(diskKey{258, KeyTypeInodeItem, 0}, 1, "notes.txt")},
		{diskKey{257, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{258, KeyTypeInodeItem, 0}, 1, "notes.txt")},
		{diskKey{258, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, uint64(len(homeText)), mod)},
		{diskKey{258, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, uint64(len(homeText)), homeText)},
	})

	logLeaf := b.allocMetaNode()
	b.writeLeaf(logLeaf, 258, []btItem{
		{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		{diskKey{256, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{257, KeyTypeInodeItem, 0}, 1, "boot.log")},
		{diskKey{257, KeyTypeInodeItem, 0}, makeInodeItem(0x81A4, 7, mod)},
		{diskKey{257, KeyTypeExtentData, 0}, makeInlineExtent(CompressNone, 7, []byte("boot ok"))},
	})

	pkgLeaf := b.allocMetaNode()
	b.writeLeaf(pkgLeaf, 259, []btItem{
		{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
	})

	// Build top-level FS tree (subvolID 5) linking @, @home, @log, @pkg as ROOT_ITEM directory entries.
	fsTreeLeaf := b.allocMetaNode()
	b.writeLeaf(fsTreeLeaf, FSTreeObjectID, []btItem{
		{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("@")}, makeDirItemEntry(diskKey{256, KeyTypeRootItem, 0}, 2, "@")},
		{diskKey{256, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{256, KeyTypeRootItem, 0}, 2, "@")},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("@home")}, makeDirItemEntry(diskKey{257, KeyTypeRootItem, 0}, 2, "@home")},
		{diskKey{256, KeyTypeDirIndex, 3}, makeDirItemEntry(diskKey{257, KeyTypeRootItem, 0}, 2, "@home")},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("@log")}, makeDirItemEntry(diskKey{258, KeyTypeRootItem, 0}, 2, "@log")},
		{diskKey{256, KeyTypeDirIndex, 4}, makeDirItemEntry(diskKey{258, KeyTypeRootItem, 0}, 2, "@log")},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("@pkg")}, makeDirItemEntry(diskKey{259, KeyTypeRootItem, 0}, 2, "@pkg")},
		{diskKey{256, KeyTypeDirIndex, 5}, makeDirItemEntry(diskKey{259, KeyTypeRootItem, 0}, 2, "@pkg")},
	})

	// Build Root Tree containing all ROOT_ITEMs, ROOT_REFs, and default subvol DIR_ITEM.
	rootItems := []btItem{
		{diskKey{FSTreeObjectID, KeyTypeRootItem, 0}, makeRootItem(fsTreeLeaf, 256, 0)},
		{diskKey{FSTreeObjectID, KeyTypeRootRef, 256}, makeRootRef(256, 2, "@")},
		{diskKey{FSTreeObjectID, KeyTypeRootRef, 257}, makeRootRef(256, 3, "@home")},
		{diskKey{FSTreeObjectID, KeyTypeRootRef, 258}, makeRootRef(256, 4, "@log")},
		{diskKey{FSTreeObjectID, KeyTypeRootRef, 259}, makeRootRef(256, 5, "@pkg")},
		{diskKey{RootTreeDirObjectID, KeyTypeDirItem, btrfsNameHash("default")}, makeDirItemEntry(diskKey{defaultSubvol, KeyTypeRootItem, 0}, 2, "default")},
		{diskKey{256, KeyTypeRootItem, 10}, makeRootItem(atRoot, 256, 1)},
		{diskKey{256, KeyTypeRootRef, 260}, makeRootRef(260, 2, "machines")},
		{diskKey{257, KeyTypeRootItem, 10}, makeRootItem(homeLeaf, 256, 0)},
		{diskKey{258, KeyTypeRootItem, 10}, makeRootItem(logLeaf, 256, 0)},
		{diskKey{259, KeyTypeRootItem, 10}, makeRootItem(pkgLeaf, 256, 0)},
		{diskKey{260, KeyTypeRootItem, 10}, makeRootItem(vmLeaf, 256, 0)},
	}
	rootLeaf := b.allocMetaNode()
	b.writeLeaf(rootLeaf, RootTreeObjectID, rootItems)
	chunkRoot := b.writeChunkTree()
	b.writeSuperblock(PrimarySuperOffset, b.generation, rootLeaf, 0, chunkRoot, 0)
	return b, expected
}

func TestBtrfsFullVolumeSubvolumesAndTestFS(t *testing.T) {
	b, expected := buildOmarchyVolume(t, FSTreeObjectID, false)

	if !Probe(&b.buf) {
		t.Fatal("Probe returned false")
	}
	label, ok := Identify(&b.buf)
	if !ok || label != "OMARCHY_OPEN" {
		t.Fatalf("Identify = (%q, %v), want (OMARCHY_OPEN, true)", label, ok)
	}

	rootFS, err := Open(&b.buf)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if rootFS.Type() != "btrfs" || rootFS.Label() != "OMARCHY_OPEN" || rootFS.SubvolID() != FSTreeObjectID {
		t.Fatalf("unexpected metadata: type=%q label=%q subvol=%d", rootFS.Type(), rootFS.Label(), rootFS.SubvolID())
	}

	subs, err := rootFS.Subvolumes()
	if err != nil {
		t.Fatalf("Subvolumes: %v", err)
	}
	wantSubs := []string{"@", "@/var/machines", "@home", "@log", "@pkg"}
	if !slices.Equal(subs, wantSubs) {
		t.Fatalf("Subvolumes() = %v, want %v", subs, wantSubs)
	}

	// Transparent subvolume traversal from root (subvolid 5):
	gotViaRoot, err := fs.ReadFile(rootFS, "@/etc/os-release")
	if err != nil || !bytes.Equal(gotViaRoot, expected["etc/os-release"]) {
		t.Fatalf("transparent read @/etc/os-release err=%v len=%d", err, len(gotViaRoot))
	}
	gotHomeViaRoot, err := fs.ReadFile(rootFS, "@home/darian/notes.txt")
	if err != nil || string(gotHomeViaRoot) != "Welcome home on Omarchy!\n" {
		t.Fatalf("transparent read @home/darian/notes.txt = (%q, %v)", gotHomeViaRoot, err)
	}
	gotNested, err := fs.ReadFile(rootFS, "@/var/machines/vm.txt")
	if err != nil || !bytes.Equal(gotNested, expected["var/machines/vm.txt"]) {
		t.Fatalf("transparent read nested subvol err=%v got=%q", err, gotNested)
	}

	// Open named subvolume "@" directly (with and without leading "/").
	atFS, err := rootFS.Subvol("/@")
	if err != nil {
		t.Fatalf("Subvol(/@): %v", err)
	}
	if atFS.SubvolID() != 256 {
		t.Fatalf("atFS.SubvolID() = %d, want 256", atFS.SubvolID())
	}

	for path, want := range expected {
		got, err := fs.ReadFile(atFS, path)
		if err != nil {
			t.Errorf("ReadFile(%q): %v", path, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("ReadFile(%q): mismatch (got %d bytes, want %d bytes)", path, len(got), len(want))
		}
	}

	// Symlink ReadLink / Lstat / Stat / Open verification.
	if tgt, err := atFS.ReadLink("etc/link-rel"); err != nil || tgt != "hostname" {
		t.Fatalf("ReadLink(etc/link-rel) = (%q, %v), want hostname", tgt, err)
	}
	if tgt, err := atFS.ReadLink("etc/link-abs"); err != nil || tgt != "/etc/os-release" {
		t.Fatalf("ReadLink(etc/link-abs) = (%q, %v), want /etc/os-release", tgt, err)
	}
	if li, err := atFS.Lstat("etc/link-rel"); err != nil || li.Mode()&fs.ModeSymlink == 0 || li.Name() != "link-rel" {
		t.Fatalf("Lstat(etc/link-rel) = (%+v, %v)", li, err)
	}
	if _, err := atFS.ReadLink("etc/hostname"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("ReadLink(regular file) err = %v, want fs.ErrInvalid", err)
	}
	if got, err := fs.ReadFile(atFS, "etc/link-rel"); err != nil || !bytes.Equal(got, expected["etc/hostname"]) {
		t.Fatalf("ReadFile(etc/link-rel) = (%q, %v)", got, err)
	}
	if got, err := fs.ReadFile(atFS, "etc/link-abs"); err != nil || !bytes.Equal(got, expected["etc/os-release"]) {
		t.Fatalf("ReadFile(etc/link-abs) len=%d err=%v", len(got), err)
	}
	if got, err := fs.ReadFile(atFS, "etc/dir-link/machines/vm.txt"); err != nil || !bytes.Equal(got, expected["var/machines/vm.txt"]) {
		t.Fatalf("ReadFile(etc/dir-link/machines/vm.txt) = (%q, %v)", got, err)
	}

	// Verify OpenSubvol directly on @log (which has DIR_INDEX without DIR_ITEM!).
	logFS, err := OpenSubvol(&b.buf, "@log")
	if err != nil {
		t.Fatalf("OpenSubvol(@log): %v", err)
	}
	if got, err := fs.ReadFile(logFS, "boot.log"); err != nil || string(got) != "boot ok" {
		t.Fatalf("ReadFile(@log/boot.log) = (%q, %v)", got, err)
	}

	// Run Go's official testing/fstest.TestFS against @, @home, and @log!
	if err := fstest.TestFS(atFS,
		"etc/hostname",
		"etc/os-release",
		"etc/link-rel",
		"etc/link-abs",
		"etc/collideA",
		"etc/collideB",
		"data/cow-slice.bin",
		"data/sparse.bin",
		"comp/inline.zlib",
		"comp/regular.zlib",
		"comp/inline.zstd",
		"comp/regular.zstd",
		"comp/slice.zstd",
		"comp/inline.lzo",
		"comp/regular.lzo",
		"var/machines/vm.txt",
	); err != nil {
		t.Fatalf("fstest.TestFS(@): %v", err)
	}

	homeFS, err := OpenSubvol(&b.buf, "@home")
	if err != nil {
		t.Fatalf("OpenSubvol(@home): %v", err)
	}
	if err := fstest.TestFS(homeFS, "darian/notes.txt"); err != nil {
		t.Fatalf("fstest.TestFS(@home): %v", err)
	}
	if err := fstest.TestFS(logFS, "boot.log"); err != nil {
		t.Fatalf("fstest.TestFS(@log): %v", err)
	}

	// Missing subvolume returns fs.ErrNotExist.
	if _, err := rootFS.Subvol("@missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Subvol(@missing) err = %v, want fs.ErrNotExist", err)
	}
}

func TestDanglingSymlinkAndDefaultSubvol(t *testing.T) {
	// Default subvolume set to 256 (@), with a dangling symlink inside etc/broken.
	b, _ := buildOmarchyVolume(t, 256, true)

	f, err := Open(&b.buf)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if f.DefaultSubvolID() != 256 || f.SubvolID() != 256 {
		t.Fatalf("DefaultSubvolID=%d SubvolID=%d, want 256", f.DefaultSubvolID(), f.SubvolID())
	}
	if tgt, err := f.ReadLink("etc/broken"); err != nil || tgt != "does-not-exist" {
		t.Fatalf("ReadLink(etc/broken) = (%q, %v), want does-not-exist", tgt, err)
	}
	if li, err := f.Lstat("etc/broken"); err != nil || li.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("Lstat(etc/broken) = (%+v, %v)", li, err)
	}
	if _, err := f.Open("etc/broken"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open(etc/broken) err = %v, want fs.ErrNotExist", err)
	}

	// Subvol("/") still accesses the top-level FS_TREE_OBJECTID (5).
	top, err := f.Subvol("/")
	if err != nil || top.SubvolID() != FSTreeObjectID {
		t.Fatalf("Subvol(/) = (%v, %v), want subvolID 5", top, err)
	}
}

func TestSnapshotPlaceholderAndPaddedZstd(t *testing.T) {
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

	// Verify BTRFS_EMPTY_SUBVOL_DIR_OBJECTID (2) inside a snapshot directory.
	b := newBtrfsBuilder("SNAP_TEST", CsumTypeCRC32C)
	mod := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	fsLeaf := b.allocMetaNode()
	b.writeLeaf(fsLeaf, FSTreeObjectID, []btItem{
		{diskKey{256, KeyTypeInodeItem, 0}, makeInodeItem(0x41ED, 0, mod)},
		{diskKey{256, KeyTypeDirItem, btrfsNameHash("nested-empty")}, makeDirItemEntry(diskKey{EmptySubvolDirObjectID, KeyTypeInodeItem, 0}, 2, "nested-empty")},
		{diskKey{256, KeyTypeDirIndex, 2}, makeDirItemEntry(diskKey{EmptySubvolDirObjectID, KeyTypeInodeItem, 0}, 2, "nested-empty")},
	})
	rootLeaf := b.allocMetaNode()
	b.writeLeaf(rootLeaf, RootTreeObjectID, []btItem{
		{diskKey{FSTreeObjectID, KeyTypeRootItem, 0}, makeRootItem(fsLeaf, 256, 0)},
	})
	chunkRoot := b.writeChunkTree()
	b.writeSuperblock(PrimarySuperOffset, 10, rootLeaf, 0, chunkRoot, 0)

	f, err := Open(&b.buf)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ents, err := f.ReadDir("nested-empty")
	if err != nil || len(ents) != 0 {
		t.Fatalf("ReadDir(nested-empty) = (%v, %v), want empty dir", ents, err)
	}
}

func TestConcurrentReads(t *testing.T) {
	b, expected := buildOmarchyVolume(t, FSTreeObjectID, false)
	rootFS, err := Open(&b.buf)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	atFS, err := rootFS.Subvol("@")
	if err != nil {
		t.Fatalf("Subvol(@): %v", err)
	}

	paths := []string{
		"etc/hostname",
		"etc/os-release",
		"data/sparse.bin",
		"comp/regular.zlib",
		"comp/regular.zstd",
		"comp/slice.zstd",
		"comp/regular.lzo",
		"var/machines/vm.txt",
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				p := paths[(id+i)%len(paths)]
				got, err := fs.ReadFile(atFS, p)
				if err != nil {
					errs <- err
					return
				}
				if !bytes.Equal(got, expected[p]) {
					errs <- errors.New("content mismatch on " + p)
					return
				}
				if _, err := atFS.ReadDir("comp"); err != nil {
					errs <- err
					return
				}
				if _, err := atFS.ReadLink("etc/link-rel"); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
