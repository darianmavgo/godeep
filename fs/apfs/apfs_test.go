package apfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"slices"
	"testing"
	"time"
)

// apfsBuilder assembles a valid binary APFS container in a byte slice with real
// Fletcher-64 checksums, NXSB, OMAP B-trees, APSB, catalog B-trees, and data blocks.
type apfsBuilder struct {
	bs   int
	blks [][]byte
}

func newAPFSBuilder(bs int) *apfsBuilder {
	b := &apfsBuilder{bs: bs}
	// Reserve block 0 for NXSB.
	b.allocBlock()
	return b
}

func (b *apfsBuilder) allocBlock() uint64 {
	idx := uint64(len(b.blks))
	b.blks = append(b.blks, make([]byte, b.bs))
	return idx
}

func (b *apfsBuilder) seal(paddr uint64, oid, xid uint64, oType, oSubType uint32) {
	blk := b.blks[paddr]
	le := binary.LittleEndian
	le.PutUint64(blk[0x08:], oid)
	le.PutUint64(blk[0x10:], xid)
	le.PutUint32(blk[0x18:], oType)
	le.PutUint32(blk[0x1C:], oSubType)
	le.PutUint64(blk[0x00:], Fletcher64(blk))
}

func (b *apfsBuilder) writeNXSB(paddr uint64, xid uint64, xpBase uint64, xpBlocks uint32, omapOID uint64, fsOIDs []uint64) {
	blk := b.blks[paddr]
	le := binary.LittleEndian
	le.PutUint32(blk[0x20:], MagicNXSB)
	le.PutUint32(blk[0x24:], uint32(b.bs))
	le.PutUint64(blk[0x28:], uint64(len(b.blks)))
	le.PutUint32(blk[0x68:], xpBlocks)
	le.PutUint64(blk[0x70:], xpBase)
	le.PutUint64(blk[0xA0:], omapOID)
	le.PutUint32(blk[0xB4:], uint32(nxMaxFileSystems))
	for i, oid := range fsOIDs {
		le.PutUint64(blk[0xB8+8*i:], oid)
	}
	b.seal(paddr, 1, xid, objEphemeral|objTypeNXSuperblock, 0)
}

func (b *apfsBuilder) writeOMAPHeader(paddr, xid, treePaddr uint64) {
	blk := b.blks[paddr]
	le := binary.LittleEndian
	le.PutUint32(blk[0x28:], objPhysical|objTypeBTree)
	le.PutUint64(blk[0x30:], treePaddr)
	b.seal(paddr, paddr, xid, objPhysical|objTypeOMAP, 0)
}

type kvPair struct {
	key []byte
	val []byte
}

func (b *apfsBuilder) writeFixedBTNode(paddr, oid, xid uint64, isRoot, isLeaf bool, level uint16, kSize, vSize int, entries []kvPair) {
	blk := b.blks[paddr]
	le := binary.LittleEndian
	var flags uint16 = btnodeFixedKVSize
	oType := objPhysical | objTypeBTreeNode
	if isRoot {
		flags |= btnodeRoot
		oType = objPhysical | objTypeBTree
	}
	if isLeaf {
		flags |= btnodeLeaf
	}
	tocLen := len(entries) * 4
	le.PutUint16(blk[0x20:], flags)
	le.PutUint16(blk[0x22:], level)
	le.PutUint32(blk[0x24:], uint32(len(entries)))
	le.PutUint16(blk[0x28:], 0)
	le.PutUint16(blk[0x2A:], uint16(tocLen))

	tocStart := btreeNodeHeaderSize
	keyBase := tocStart + tocLen
	valEnd := b.bs
	if isRoot {
		valEnd -= btreeInfoSize
		info := blk[valEnd:]
		le.PutUint32(info[0:], 0)
		le.PutUint32(info[4:], uint32(b.bs))
		le.PutUint32(info[8:], uint32(kSize))
		le.PutUint32(info[12:], uint32(vSize))
		le.PutUint64(info[24:], uint64(len(entries)))
	}

	kCur := 0
	vCur := 0
	for i, e := range entries {
		vCur += len(e.val)
		le.PutUint16(blk[tocStart+4*i:], uint16(kCur))
		le.PutUint16(blk[tocStart+4*i+2:], uint16(vCur))
		copy(blk[keyBase+kCur:], e.key)
		copy(blk[valEnd-vCur:], e.val)
		kCur += len(e.key)
	}
	b.seal(paddr, oid, xid, oType, objTypeOMAP)
}

func (b *apfsBuilder) writeVarBTNode(paddr, oid, xid uint64, isRoot, isLeaf bool, level uint16, entries []kvPair) {
	blk := b.blks[paddr]
	le := binary.LittleEndian
	var flags uint16
	oType := objVirtual | objTypeBTreeNode
	if isRoot {
		flags |= btnodeRoot
		oType = objVirtual | objTypeBTree
	}
	if isLeaf {
		flags |= btnodeLeaf
	}
	tocLen := len(entries) * 8
	le.PutUint16(blk[0x20:], flags)
	le.PutUint16(blk[0x22:], level)
	le.PutUint32(blk[0x24:], uint32(len(entries)))
	le.PutUint16(blk[0x28:], 0)
	le.PutUint16(blk[0x2A:], uint16(tocLen))

	tocStart := btreeNodeHeaderSize
	keyBase := tocStart + tocLen
	valEnd := b.bs
	if isRoot {
		valEnd -= btreeInfoSize
		info := blk[valEnd:]
		le.PutUint32(info[4:], uint32(b.bs))
		le.PutUint64(info[24:], uint64(len(entries)))
	}

	kCur := 0
	vCur := 0
	for i, e := range entries {
		vCur += len(e.val)
		off := tocStart + 8*i
		le.PutUint16(blk[off:], uint16(kCur))
		le.PutUint16(blk[off+2:], uint16(len(e.key)))
		le.PutUint16(blk[off+4:], uint16(vCur))
		le.PutUint16(blk[off+6:], uint16(len(e.val)))
		copy(blk[keyBase+kCur:], e.key)
		copy(blk[valEnd-vCur:], e.val)
		kCur += len(e.key)
	}
	b.seal(paddr, oid, xid, oType, objTypeFSTree)
}

func (b *apfsBuilder) writeAPSB(paddr, oid, xid uint64, name string, role uint16, fsFlags uint64, volOMAPPaddr, rootTreeOID uint64) {
	blk := b.blks[paddr]
	le := binary.LittleEndian
	le.PutUint32(blk[0x20:], MagicAPSB)
	le.PutUint32(blk[0x74:], objVirtual|objTypeBTree)
	le.PutUint64(blk[0x80:], volOMAPPaddr)
	le.PutUint64(blk[0x88:], rootTreeOID)
	le.PutUint64(blk[0x108:], fsFlags)
	copy(blk[0x2C0:0x3C0], name)
	le.PutUint16(blk[0x3C4:], role)
	b.seal(paddr, oid, xid, objVirtual|objTypeFS, 0)
}

func (b *apfsBuilder) bytes() []byte {
	out := make([]byte, len(b.blks)*b.bs)
	for i, blk := range b.blks {
		copy(out[i*b.bs:], blk)
	}
	return out
}

func omapKey(oid, xid uint64) []byte {
	buf := make([]byte, 16)
	binary.LittleEndian.PutUint64(buf[0:], oid)
	binary.LittleEndian.PutUint64(buf[8:], xid)
	return buf
}

func omapVal(paddr uint64) []byte {
	buf := make([]byte, 16)
	binary.LittleEndian.PutUint32(buf[4:], 4096)
	binary.LittleEndian.PutUint64(buf[8:], paddr)
	return buf
}

func u64Val(v uint64) []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint64(buf, v)
	return buf
}

func jKey(objID uint64, recType uint8) []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint64(buf, (uint64(recType)<<60)|(objID&objIDMask))
	return buf
}

func inodeVal(parentID, privateID uint64, mode uint16, size uint64, mod time.Time) []byte {
	// 0x5C fixed header + xf_blob_t (4 bytes) + 1 x_field_t (4 bytes) + 40-byte j_dstream_t
	buf := make([]byte, 0x5C+4+4+40)
	le := binary.LittleEndian
	le.PutUint64(buf[0x00:], parentID)
	le.PutUint64(buf[0x08:], privateID)
	le.PutUint64(buf[0x10:], uint64(mod.UnixNano()))
	le.PutUint64(buf[0x18:], uint64(mod.UnixNano()))
	le.PutUint16(buf[0x50:], mode)
	le.PutUint64(buf[0x54:], size)
	// Extended field: INO_EXT_TYPE_DSTREAM (type 8, size 40)
	le.PutUint16(buf[0x5C:], 1)
	le.PutUint16(buf[0x5E:], 40)
	buf[0x60] = inoExtTypeDStream
	le.PutUint16(buf[0x62:], 40)
	le.PutUint64(buf[0x64:], size)
	return buf
}

func dirRecHashedKey(parentID uint64, name string) []byte {
	nameBytes := append([]byte(name), 0)
	buf := make([]byte, 12+len(nameBytes))
	le := binary.LittleEndian
	le.PutUint64(buf[0:], (uint64(RecTypeDirRec)<<60)|(parentID&objIDMask))
	// Non-zero upper hash bits + 10-bit name length (including NUL).
	le.PutUint32(buf[8:], (0x1234<<10)|uint32(len(nameBytes)))
	copy(buf[12:], nameBytes)
	return buf
}

func dirRecVal(fileID uint64, dt uint16) []byte {
	buf := make([]byte, 18)
	binary.LittleEndian.PutUint64(buf[0:], fileID)
	binary.LittleEndian.PutUint16(buf[16:], dt)
	return buf
}

func fileExtentKey(privateID, logicalAddr uint64) []byte {
	buf := make([]byte, 16)
	binary.LittleEndian.PutUint64(buf[0:], (uint64(RecTypeFileExtent)<<60)|(privateID&objIDMask))
	binary.LittleEndian.PutUint64(buf[8:], logicalAddr)
	return buf
}

func fileExtentVal(length, physBlock uint64) []byte {
	buf := make([]byte, 24)
	binary.LittleEndian.PutUint64(buf[0:], length)
	binary.LittleEndian.PutUint64(buf[8:], physBlock)
	return buf
}

func symlinkXattrKey(ino uint64) []byte {
	name := append([]byte("com.apple.fs.symlink"), 0)
	buf := make([]byte, 10+len(name))
	binary.LittleEndian.PutUint64(buf[0:], (uint64(RecTypeXattr)<<60)|(ino&objIDMask))
	binary.LittleEndian.PutUint16(buf[8:], uint16(len(name)))
	copy(buf[10:], name)
	return buf
}

func symlinkXattrVal(target string) []byte {
	data := append([]byte(target), 0)
	buf := make([]byte, 4+len(data))
	binary.LittleEndian.PutUint16(buf[0:], xattrDataEmbedded)
	binary.LittleEndian.PutUint16(buf[2:], uint16(len(data)))
	copy(buf[4:], data)
	return buf
}

func TestFletcher64(t *testing.T) {
	blk := make([]byte, 4096)
	binary.LittleEndian.PutUint64(blk[8:], 0x1122334455667788)
	binary.LittleEndian.PutUint32(blk[0x20:], MagicNXSB)
	ck := Fletcher64(blk)
	binary.LittleEndian.PutUint64(blk[0:], ck)
	if !verifyChecksum(blk) {
		t.Fatalf("verifyChecksum failed for valid Fletcher-64 block")
	}
	blk[123] ^= 0x01
	if verifyChecksum(blk) {
		t.Fatalf("verifyChecksum accepted corrupted block")
	}
}

func TestUnencryptedAPFSReadDirAndReadFile(t *testing.T) {
	b := newAPFSBuilder(4096)
	const xid = uint64(42)
	mod := time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC)

	// Allocate blocks for data, catalog (2-level B-tree), volume OMAP, APSB, container OMAP (2-level), and checkpoint.
	dataBlk1 := b.allocBlock()
	dataBlk2 := b.allocBlock()
	dataBlkSmall := b.allocBlock()
	catLeaf1 := b.allocBlock()
	catLeaf2 := b.allocBlock()
	catRoot := b.allocBlock()
	volOMAPTree := b.allocBlock()
	volOMAPHdr := b.allocBlock()
	apsbBlk := b.allocBlock()
	prebootBlk := b.allocBlock()
	cOMAPIdx := b.allocBlock()
	cOMAPLeaf := b.allocBlock()
	cOMAPHdr := b.allocBlock()
	xpBlk := b.allocBlock()

	// Write file contents:
	// - "hello.txt" (ino 10, privateID 100): single block
	helloText := "Hello from PureGo APFS!\n"
	copy(b.blks[dataBlkSmall], helloText)

	// - "docs/multi.bin" (ino 12, privateID 120): 4096 bytes dataBlk1 + 4096 sparse zeros + 12 bytes dataBlk2 = 8204 bytes
	part1 := bytes.Repeat([]byte("A"), 4096)
	part3 := []byte("TAIL-BYTES!!")
	copy(b.blks[dataBlk1], part1)
	copy(b.blks[dataBlk2], part3)
	wantMulti := make([]byte, 4096+4096+len(part3))
	copy(wantMulti[0:4096], part1)
	copy(wantMulti[8192:], part3)

	// Build 2-level catalog B-tree (virtual OIDs: root=500, leaf1=501, leaf2=502):
	// Leaf 1 holds inodes 2 (root), 10 (hello.txt), 11 (docs dir), 12 (multi.bin), 13 (link -> hello.txt)
	leaf1Entries := []kvPair{
		{jKey(rootDirIno, RecTypeInode), inodeVal(1, rootDirIno, 0x41ED, 0, mod)},
		{dirRecHashedKey(rootDirIno, "docs"), dirRecVal(11, 4)},
		{dirRecHashedKey(rootDirIno, "hello.txt"), dirRecVal(10, 8)},
		{dirRecHashedKey(rootDirIno, "link.txt"), dirRecVal(13, 10)},
		{jKey(10, RecTypeInode), inodeVal(rootDirIno, 100, 0x81A4, uint64(len(helloText)), mod)},
		{jKey(11, RecTypeInode), inodeVal(rootDirIno, 11, 0x41ED, 0, mod)},
		{dirRecHashedKey(11, "multi.bin"), dirRecVal(12, 8)},
	}
	// Leaf 2 holds inode 12, symlink inode 13 + xattr, and extents for privateIDs 100 and 120.
	leaf2Entries := []kvPair{
		{jKey(12, RecTypeInode), inodeVal(11, 120, 0x81A4, uint64(len(wantMulti)), mod)},
		{jKey(13, RecTypeInode), inodeVal(rootDirIno, 13, 0xA1FF, uint64(len("hello.txt")), mod)},
		{symlinkXattrKey(13), symlinkXattrVal("hello.txt")},
		{fileExtentKey(100, 0), fileExtentVal(4096, dataBlkSmall)},
		{fileExtentKey(120, 0), fileExtentVal(4096, dataBlk1)},
		{fileExtentKey(120, 8192), fileExtentVal(4096, dataBlk2)},
	}
	b.writeVarBTNode(catLeaf1, 501, xid, false, true, 0, leaf1Entries)
	b.writeVarBTNode(catLeaf2, 502, xid, false, true, 0, leaf2Entries)
	b.writeVarBTNode(catRoot, 500, xid, true, false, 1, []kvPair{
		{leaf1Entries[0].key, u64Val(501)},
		{leaf2Entries[0].key, u64Val(502)},
	})

	// Volume OMAP maps catalog virtual OIDs 500, 501, 502 -> physical blocks.
	b.writeFixedBTNode(volOMAPTree, volOMAPTree, xid, true, true, 0, 16, 16, []kvPair{
		{omapKey(500, xid), omapVal(catRoot)},
		{omapKey(501, xid), omapVal(catLeaf1)},
		{omapKey(502, xid), omapVal(catLeaf2)},
	})
	b.writeOMAPHeader(volOMAPHdr, xid, volOMAPTree)

	// Two volumes in container: Preboot (oid 1001, role PREBOOT) and Macintosh HD (oid 1002, role SYSTEM, unencrypted).
	b.writeAPSB(prebootBlk, 1001, xid, "Preboot", volRolePreboot, apfsFSUnencrypted, volOMAPHdr, 500)
	b.writeAPSB(apsbBlk, 1002, xid, "Macintosh HD", volRoleSystem, apfsFSUnencrypted, volOMAPHdr, 500)

	// 2-level Container OMAP mapping 1001 -> prebootBlk, 1002 -> apsbBlk.
	b.writeFixedBTNode(cOMAPLeaf, cOMAPLeaf, xid, false, true, 0, 16, 16, []kvPair{
		{omapKey(1001, xid), omapVal(prebootBlk)},
		{omapKey(1002, xid), omapVal(apsbBlk)},
	})
	b.writeFixedBTNode(cOMAPIdx, cOMAPIdx, xid, true, false, 1, 16, 16, []kvPair{
		{omapKey(1001, xid), u64Val(cOMAPLeaf)},
	})
	b.writeOMAPHeader(cOMAPHdr, xid, cOMAPIdx)

	// Block 0 holds older xid (10) with stale fsOIDs; checkpoint descriptor area at xpBlk holds latest xid (42)!
	b.writeNXSB(0, 10, xpBlk, 1, cOMAPHdr, []uint64{1001})
	b.writeNXSB(xpBlk, xid, xpBlk, 1, cOMAPHdr, []uint64{1001, 1002})

	r := bytes.NewReader(b.bytes())

	if !Probe(r) {
		t.Fatal("Probe returned false for valid APFS container")
	}
	label, ok := Identify(r)
	if !ok || label != "Macintosh HD" {
		t.Fatalf("Identify = (%q, %v), want (%q, true)", label, ok, "Macintosh HD")
	}
	vols, err := Volumes(r)
	if err != nil || len(vols) != 2 {
		t.Fatalf("Volumes = (%+v, %v), want 2 volumes", vols, err)
	}

	f, err := Open(r)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if f.Type() != "apfs" || f.Label() != "Macintosh HD" || f.Encrypted() {
		t.Fatalf("FS metadata: type=%q label=%q encrypted=%v", f.Type(), f.Label(), f.Encrypted())
	}

	// Verify ReadDir on root and subdirectory.
	ents, err := fs.ReadDir(f, ".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"docs", "hello.txt", "link.txt"}) {
		t.Fatalf("ReadDir(.) = %v, want [docs hello.txt link.txt]", names)
	}

	subEnts, err := fs.ReadDir(f, "docs")
	if err != nil || len(subEnts) != 1 || subEnts[0].Name() != "multi.bin" {
		t.Fatalf("ReadDir(docs) = (%v, %v), want [multi.bin]", subEnts, err)
	}

	// Verify ReadFile on regular file, symlink, and multi-extent sparse file.
	gotHello, err := fs.ReadFile(f, "hello.txt")
	if err != nil || string(gotHello) != helloText {
		t.Fatalf("ReadFile(hello.txt) = (%q, %v), want %q", gotHello, err, helloText)
	}
	gotLink, err := fs.ReadFile(f, "link.txt")
	if err != nil || string(gotLink) != helloText {
		t.Fatalf("ReadFile(link.txt) = (%q, %v), want %q", gotLink, err, helloText)
	}
	gotMulti, err := fs.ReadFile(f, "docs/multi.bin")
	if err != nil || !bytes.Equal(gotMulti, wantMulti) {
		t.Fatalf("ReadFile(docs/multi.bin) len=%d err=%v (want len=%d)", len(gotMulti), err, len(wantMulti))
	}

	// Verify Stat and ModTime.
	st, err := fs.Stat(f, "hello.txt")
	if err != nil || st.Size() != int64(len(helloText)) || !st.ModTime().Equal(mod) {
		t.Fatalf("Stat(hello.txt) = (%+v, %v)", st, err)
	}

	// Non-existent path returns fs.ErrNotExist.
	if _, err := fs.ReadFile(f, "does-not-exist"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadFile(missing) err = %v, want fs.ErrNotExist", err)
	}
}

func TestEncryptedAPFSDetection(t *testing.T) {
	b := newAPFSBuilder(4096)
	const xid = uint64(7)

	apsbBlk := b.allocBlock()
	cOMAPTree := b.allocBlock()
	cOMAPHdr := b.allocBlock()

	// FileVault encrypted volume: APFS_FS_UNENCRYPTED (0x1) bit is NOT set.
	b.writeAPSB(apsbBlk, 2001, xid, "Macintosh HD", volRoleData, 0, 0, 0)
	b.writeFixedBTNode(cOMAPTree, cOMAPTree, xid, true, true, 0, 16, 16, []kvPair{
		{omapKey(2001, xid), omapVal(apsbBlk)},
	})
	b.writeOMAPHeader(cOMAPHdr, xid, cOMAPTree)
	b.writeNXSB(0, xid, 0, 0, cOMAPHdr, []uint64{2001})

	r := bytes.NewReader(b.bytes())

	label, ok := Identify(r)
	if !ok || label != "Macintosh HD (APFS encrypted)" {
		t.Fatalf("Identify = (%q, %v), want (%q, true)", label, ok, "Macintosh HD (APFS encrypted)")
	}

	f, err := Open(r)
	if err != nil {
		t.Fatalf("Open encrypted volume failed: %v", err)
	}
	if !f.Encrypted() || f.Label() != "Macintosh HD (APFS encrypted)" {
		t.Fatalf("Encrypted=%v Label=%q", f.Encrypted(), f.Label())
	}

	if _, err := f.ReadDir("."); !errors.Is(err, ErrEncrypted) {
		t.Errorf("ReadDir(.) err = %v, want ErrEncrypted", err)
	}
	if _, err := f.ReadFile("Users/test.txt"); !errors.Is(err, ErrEncrypted) {
		t.Errorf("ReadFile err = %v, want ErrEncrypted", err)
	}
	if _, err := f.Stat("."); !errors.Is(err, ErrEncrypted) {
		t.Errorf("Stat(.) err = %v, want ErrEncrypted", err)
	}
	if _, err := f.Open("hello.txt"); !errors.Is(err, ErrEncrypted) {
		t.Errorf("Open(hello.txt) err = %v, want ErrEncrypted", err)
	}
}
