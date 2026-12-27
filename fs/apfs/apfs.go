// Package apfs implements a pure-Go read-only Apple File System (APFS) reader
// exposing an APFS volume as an io/fs.FS (Open, Stat, ReadDir, ReadFile).
//
// It parses the NX container superblock (checking the checkpoint descriptor
// area for the latest valid transaction), verifies Fletcher-64 block checksums,
// walks the container OMAP B-tree to locate APFS volume superblocks (APSB),
// detects FileVault / volume encryption, and for unencrypted volumes traverses
// the volume OMAP and catalog B-tree (inodes, directory records, file extents,
// and inline symlink xattrs).
package apfs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"time"

	"godeep/fs/rofs"
)

// ErrEncrypted is returned when attempting to read directories or files from
// an encrypted (FileVault) APFS volume.
var ErrEncrypted = errors.New("apfs: volume is encrypted (FileVault)")

// APFS on-disk magic numbers (little-endian).
const (
	MagicNXSB uint32 = 0x4253584E // "NXSB"
	MagicAPSB uint32 = 0x42535041 // "APSB"
)

// Object type values (low 16 bits of obj_phys_t.o_type) and storage flags (high 16 bits).
const (
	objTypeMask      uint32 = 0x0000FFFF
	objStorageMask   uint32 = 0xFFFF0000
	objVirtual       uint32 = 0x00000000
	objPhysical      uint32 = 0x40000000
	objEphemeral     uint32 = 0x80000000
	objEncryptedFlag uint32 = 0x10000000

	objTypeNXSuperblock uint32 = 0x0001
	objTypeBTree        uint32 = 0x0002
	objTypeBTreeNode    uint32 = 0x0003
	objTypeOMAP         uint32 = 0x000B
	objTypeFS           uint32 = 0x000D
	objTypeFSTree       uint32 = 0x000E
)

// B-tree node flags (btree_node_phys_t.btn_flags).
const (
	btnodeRoot        uint16 = 0x0001
	btnodeLeaf        uint16 = 0x0002
	btnodeFixedKVSize uint16 = 0x0004
	btnodeHashed      uint16 = 0x0008

	btreeNodeHeaderSize = 56 // 32-byte obj_phys_t + 24-byte btree_node_phys_t fields
	btreeInfoSize       = 40 // btree_info_t footer at end of root node
)

// OMAP value flags.
const omapValDeleted uint32 = 0x00000001

// APFS volume superblock flags & incompatible feature flags.
const (
	apfsFSUnencrypted uint64 = 0x00000001
	apfsFSOneKey      uint64 = 0x00000008

	apfsIncompatCaseInsensitive uint64 = 0x00000001

	// Volume roles (apfs_superblock_t.apfs_role).
	volRoleNone     uint16 = 0x0000
	volRoleSystem   uint16 = 0x0001
	volRoleUser     uint16 = 0x0002
	volRoleRecovery uint16 = 0x0004
	volRoleVM       uint16 = 0x0008
	volRolePreboot  uint16 = 0x0010
	volRoleData     uint16 = 0x0040
)

// Catalog (FSTree) B-tree record types (upper 4 bits of j_key_t.obj_id_and_type).
const (
	RecTypeInode      uint8 = 3 // APFS_TYPE_INODE
	RecTypeXattr      uint8 = 4 // APFS_TYPE_XATTR
	RecTypeFileExtent uint8 = 8 // APFS_TYPE_FILE_EXTENT
	RecTypeDirRec     uint8 = 9 // APFS_TYPE_DIR_REC

	objIDMask uint64 = 0x0FFFFFFFFFFFFFFF

	rootDirIno uint64 = 2 // ROOT_DIR_INO_NUM

	// Inode extended field types (xf_blob_t).
	inoExtTypeName    uint8 = 4 // INO_EXT_TYPE_NAME
	inoExtTypeDStream uint8 = 8 // INO_EXT_TYPE_DSTREAM

	// Xattr flags.
	xattrDataEmbedded uint16 = 0x0002
)

const (
	nxMaxFileSystems    = 100
	nxMaxXPDescScan     = 4096
	maxBTreeDepth       = 16
	minBlockSize        = 4096
	maxBlockSize        = 65536
	nxXPDescBlocksTree  = 0x80000000
	nxSuperblockMinSize = 0x3D8
	apsbMinSize         = 0x3C6
)

// Fletcher64 computes the APFS Fletcher-64 checksum over blk[8:].
// The resulting 64-bit value matches obj_phys_t.o_cksum stored in blk[0:8].
func Fletcher64(blk []byte) uint64 {
	const mod = uint64(0xFFFFFFFF)
	var sum1, sum2 uint64
	for i := 8; i+4 <= len(blk); i += 4 {
		sum1 = (sum1 + uint64(binary.LittleEndian.Uint32(blk[i:]))) % mod
		sum2 = (sum2 + sum1) % mod
	}
	check1 := mod - ((sum1 + sum2) % mod)
	check2 := mod - ((sum1 + check1) % mod)
	return (check2 << 32) | check1
}

// verifyChecksum verifies obj_phys_t.o_cksum at blk[0:8] using Fletcher-64.
func verifyChecksum(blk []byte) bool {
	if len(blk) < 32 {
		return false
	}
	return Fletcher64(blk) == binary.LittleEndian.Uint64(blk[:8])
}

// nxSuperblock holds parsed fields from nx_superblock_t.
type nxSuperblock struct {
	xid          uint64
	blockSize    int64
	blockCount   uint64
	xpDescBlocks uint32
	xpDescBase   uint64
	omapOID      uint64
	fsOIDs       []uint64
}

// VolumeInfo describes a volume inside an APFS container.
type VolumeInfo struct {
	Index           int
	OID             uint64
	Name            string
	Role            uint16
	Encrypted       bool
	VolumeGroupUUID string
}

// apsbInfo holds parsed fields from apfs_superblock_t.
type apsbInfo struct {
	xid          uint64
	fsIndex      uint32
	incompat     uint64
	rootTreeType uint32
	omapOID      uint64
	rootTreeOID  uint64
	fsFlags      uint64
	cryptoFlags  uint32
	volName      string
	role         uint16
	encrypted    bool
	volGroupUUID string
}

// FS is a read-only APFS volume implementing io/fs.FS, fs.StatFS,
// fs.ReadDirFS, fs.ReadFileFS, and vfs.Volume.
type FS struct {
	rofs.FS
	r              io.ReaderAt
	bs             int64
	blockCount     uint64
	xid            uint64
	volOMAPTree    uint64 // physical block address of volume OMAP B-tree root
	rootTreeOID    uint64 // catalog B-tree root (virtual OID or physical paddr)
	rootTreeIsPhys bool
	label          string
	rawName        string
	encrypted      bool
}

// Probe reports whether r starts with a valid APFS NX container superblock.
func Probe(r io.ReaderAt) bool {
	_, err := parseNXBlock0(r)
	return err == nil
}

// Identify detects an APFS container on r and returns its primary volume label.
// For FileVault / encrypted volumes, the label includes "(APFS encrypted)".
func Identify(r io.ReaderAt) (label string, ok bool) {
	nx, err := loadLatestNX(r)
	if err != nil {
		return "", false
	}
	vol, err := selectVolume(r, nx, -1)
	if err != nil {
		return "Apple APFS", true
	}
	return formatVolumeLabel(vol), true
}

// Volumes lists all readable APFS volumes in the container on r.
func Volumes(r io.ReaderAt) ([]VolumeInfo, error) {
	nx, err := loadLatestNX(r)
	if err != nil {
		return nil, err
	}
	vols, err := loadContainerVolumes(r, nx)
	if err != nil {
		return nil, err
	}
	out := make([]VolumeInfo, 0, len(vols))
	for i, v := range vols {
		out = append(out, VolumeInfo{
			Index:           i,
			OID:             v.oid,
			Name:            v.apsb.volName,
			Role:            v.apsb.role,
			Encrypted:       v.apsb.encrypted,
			VolumeGroupUUID: v.apsb.volGroupUUID,
		})
	}
	return out, nil
}

// Open mounts the primary volume in the APFS container on r read-only.
// If the volume is FileVault-encrypted, Open still succeeds so the volume's
// name and metadata can be inspected, while directory/file reads return ErrEncrypted.
func Open(r io.ReaderAt) (*FS, error) {
	return OpenVolume(r, -1)
}

// OpenVolume mounts a specific volume index (or the primary volume if volIndex < 0)
// from the APFS container on r read-only.
func OpenVolume(r io.ReaderAt, volIndex int) (*FS, error) {
	nx, err := loadLatestNX(r)
	if err != nil {
		return nil, err
	}
	apsb, err := selectVolume(r, nx, volIndex)
	if err != nil {
		return nil, err
	}
	f := &FS{
		r:              r,
		bs:             nx.blockSize,
		blockCount:     nx.blockCount,
		xid:            max(nx.xid, apsb.xid),
		rootTreeOID:    apsb.rootTreeOID,
		rootTreeIsPhys: apsb.rootTreeType&objStorageMask == objPhysical,
		label:          formatVolumeLabel(apsb),
		rawName:        apsb.volName,
		encrypted:      apsb.encrypted,
	}
	if !f.encrypted {
		omapRoot, err := readOMAPTreeRoot(r, f.bs, f.blockCount, apsb.omapOID)
		if err != nil {
			return nil, fmt.Errorf("apfs: volume omap: %w", err)
		}
		f.volOMAPTree = omapRoot
		// Verify the root catalog node isn't encrypted either.
		if rootBlk, err := f.readCatalogNode(f.rootTreeOID); err == nil {
			if binary.LittleEndian.Uint32(rootBlk[0x18:])&objEncryptedFlag != 0 {
				f.encrypted = true
				f.label = formatEncryptedLabel(f.rawName)
			}
		}
	}
	f.FS = rofs.FS{
		Root: func() (rofs.Node, error) {
			if f.encrypted {
				return nil, ErrEncrypted
			}
			return f.lookupInode(rootDirIno, ".")
		},
		Fold: apsb.incompat&apfsIncompatCaseInsensitive != 0,
	}
	return f, nil
}

// Type returns "apfs".
func (f *FS) Type() string { return "apfs" }

// Label returns the APFS volume name (with "(APFS encrypted)" suffix when encrypted).
func (f *FS) Label() string { return f.label }

// Encrypted reports whether the APFS volume is encrypted (FileVault).
func (f *FS) Encrypted() bool { return f.encrypted }

// Open opens the named file or directory. On encrypted volumes it returns ErrEncrypted.
func (f *FS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if f.encrypted {
		return nil, &fs.PathError{Op: "open", Path: name, Err: ErrEncrypted}
	}
	return f.FS.Open(name)
}

// Stat returns FileInfo describing the named file or directory.
func (f *FS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if f.encrypted {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: ErrEncrypted}
	}
	file, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

// ReadDir reads the named directory and returns sorted directory entries.
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	if f.encrypted {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: ErrEncrypted}
	}
	file, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	rd, ok := file.(fs.ReadDirFile)
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	ents, err := rd.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	return ents, nil
}

// ReadFile reads the named file and returns its contents.
func (f *FS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrInvalid}
	}
	if f.encrypted {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: ErrEncrypted}
	}
	file, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func formatEncryptedLabel(name string) string {
	if name == "" {
		return "APFS encrypted"
	}
	return name + " (APFS encrypted)"
}

func formatVolumeLabel(v *apsbInfo) string {
	if v == nil {
		return "Apple APFS"
	}
	if v.encrypted {
		return formatEncryptedLabel(v.volName)
	}
	if v.volName != "" {
		return v.volName
	}
	return "Apple APFS"
}

// parseNXBlock0 reads and validates the NX superblock at block 0.
func parseNXBlock0(r io.ReaderAt) (*nxSuperblock, error) {
	buf := make([]byte, minBlockSize)
	if _, err := r.ReadAt(buf, 0); err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	if le.Uint32(buf[0x20:]) != MagicNXSB {
		return nil, errors.New("apfs: missing NXSB magic")
	}
	bs := int64(le.Uint32(buf[0x24:]))
	if bs < minBlockSize || bs > maxBlockSize || bs&(bs-1) != 0 {
		return nil, fmt.Errorf("apfs: invalid block size %d", bs)
	}
	if bs > int64(len(buf)) {
		buf = make([]byte, bs)
		if _, err := r.ReadAt(buf, 0); err != nil {
			return nil, err
		}
	}
	return parseNXBytes(buf)
}

func parseNXBytes(blk []byte) (*nxSuperblock, error) {
	if len(blk) < nxSuperblockMinSize {
		return nil, errors.New("apfs: short NX superblock")
	}
	if !verifyChecksum(blk) {
		return nil, errors.New("apfs: NX superblock checksum mismatch")
	}
	le := binary.LittleEndian
	if le.Uint32(blk[0x18:])&objTypeMask != objTypeNXSuperblock {
		return nil, errors.New("apfs: bad NX object type")
	}
	if le.Uint32(blk[0x20:]) != MagicNXSB {
		return nil, errors.New("apfs: missing NXSB magic")
	}
	bs := int64(le.Uint32(blk[0x24:]))
	if bs < minBlockSize || bs > maxBlockSize || bs&(bs-1) != 0 || int64(len(blk)) != bs {
		return nil, fmt.Errorf("apfs: invalid block size %d", bs)
	}
	nx := &nxSuperblock{
		xid:          le.Uint64(blk[0x10:]),
		blockSize:    bs,
		blockCount:   le.Uint64(blk[0x28:]),
		xpDescBlocks: le.Uint32(blk[0x68:]),
		xpDescBase:   le.Uint64(blk[0x70:]),
		omapOID:      le.Uint64(blk[0xA0:]),
	}
	maxFS := int(le.Uint32(blk[0xB4:]))
	if maxFS == 0 || maxFS > nxMaxFileSystems {
		maxFS = nxMaxFileSystems
	}
	for i := 0; i < maxFS; i++ {
		if oid := le.Uint64(blk[0xB8+8*i:]); oid != 0 {
			nx.fsOIDs = append(nx.fsOIDs, oid)
		}
	}
	return nx, nil
}

// loadLatestNX reads block 0 and scans the checkpoint descriptor area (when
// contiguous) to find the valid NX superblock with the highest transaction ID.
func loadLatestNX(r io.ReaderAt) (*nxSuperblock, error) {
	best, err := parseNXBlock0(r)
	if err != nil {
		return nil, err
	}
	if best.xpDescBlocks == 0 || best.xpDescBlocks&nxXPDescBlocksTree != 0 || best.xpDescBase == 0 {
		return best, nil
	}
	count := best.xpDescBlocks
	if count > nxMaxXPDescScan {
		count = nxMaxXPDescScan
	}
	blk := make([]byte, best.blockSize)
	for i := uint32(0); i < count; i++ {
		paddr := best.xpDescBase + uint64(i)
		if best.blockCount > 0 && paddr >= best.blockCount {
			break
		}
		if _, err := r.ReadAt(blk, int64(paddr)*best.blockSize); err != nil {
			break
		}
		cand, err := parseNXBytes(blk)
		if err != nil {
			continue
		}
		if cand.xid > best.xid {
			best = cand
		}
	}
	return best, nil
}

type containerVol struct {
	oid  uint64
	apsb *apsbInfo
}

func loadContainerVolumes(r io.ReaderAt, nx *nxSuperblock) ([]containerVol, error) {
	omapRoot, err := readOMAPTreeRoot(r, nx.blockSize, nx.blockCount, nx.omapOID)
	if err != nil {
		return nil, fmt.Errorf("apfs: container omap: %w", err)
	}
	var vols []containerVol
	for _, fsOID := range nx.fsOIDs {
		paddr, err := lookupOMAP(r, nx.blockSize, nx.blockCount, omapRoot, fsOID, nx.xid)
		if err != nil {
			continue
		}
		blk, err := readVerifiedBlock(r, nx.blockSize, nx.blockCount, paddr)
		if err != nil {
			continue
		}
		apsb, err := parseAPSB(blk)
		if err != nil {
			continue
		}
		vols = append(vols, containerVol{oid: fsOID, apsb: apsb})
	}
	if len(vols) == 0 {
		return nil, errors.New("apfs: no readable volumes in container")
	}
	return vols, nil
}

func selectVolume(r io.ReaderAt, nx *nxSuperblock, index int) (*apsbInfo, error) {
	vols, err := loadContainerVolumes(r, nx)
	if err != nil {
		return nil, err
	}
	if index >= 0 {
		if index >= len(vols) {
			return nil, fmt.Errorf("apfs: volume index %d out of range (%d volumes)", index, len(vols))
		}
		return vols[index].apsb, nil
	}
	best := vols[0].apsb
	bestScore := volumeScore(best)
	for _, v := range vols[1:] {
		if sc := volumeScore(v.apsb); sc > bestScore {
			best, bestScore = v.apsb, sc
		}
	}
	return best, nil
}

func volumeScore(v *apsbInfo) int {
	switch v.role {
	case volRoleSystem:
		return 50
	case volRoleData:
		return 45
	case volRoleUser:
		return 40
	case volRoleNone:
		return 35
	case volRolePreboot:
		return 10
	case volRoleRecovery:
		return 5
	case volRoleVM:
		return 1
	default:
		return 20
	}
}

func parseAPSB(blk []byte) (*apsbInfo, error) {
	if len(blk) < apsbMinSize {
		return nil, errors.New("apfs: short APSB superblock")
	}
	le := binary.LittleEndian
	if le.Uint32(blk[0x18:])&objTypeMask != objTypeFS {
		return nil, errors.New("apfs: bad APSB object type")
	}
	if le.Uint32(blk[0x20:]) != MagicAPSB {
		return nil, errors.New("apfs: missing APSB magic")
	}
	rawName := blk[0x2C0:0x3C0]
	if nul := strings.IndexByte(string(rawName), 0); nul >= 0 {
		rawName = rawName[:nul]
	}
	fsFlags := le.Uint64(blk[0x108:])
	cryptoFlags := le.Uint32(blk[0x64:])
	encrypted := (fsFlags&apfsFSUnencrypted) == 0 || (fsFlags&apfsFSOneKey) != 0
	var vgUUID string
	if len(blk) >= 0x400 {
		vg := blk[0x3F0:0x400]
		allZero := true
		for _, b := range vg {
			if b != 0 {
				allZero = false
				break
			}
		}
		if !allZero {
			vgUUID = fmt.Sprintf("%02X%02X%02X%02X-%02X%02X-%02X%02X-%02X%02X-%02X%02X%02X%02X%02X%02X",
				vg[0], vg[1], vg[2], vg[3], vg[4], vg[5], vg[6], vg[7],
				vg[8], vg[9], vg[10], vg[11], vg[12], vg[13], vg[14], vg[15])
		}
	}
	return &apsbInfo{
		xid:          le.Uint64(blk[0x10:]),
		fsIndex:      le.Uint32(blk[0x24:]),
		incompat:     le.Uint64(blk[0x38:]),
		rootTreeType: le.Uint32(blk[0x74:]),
		omapOID:      le.Uint64(blk[0x80:]),
		rootTreeOID:  le.Uint64(blk[0x88:]),
		fsFlags:      fsFlags,
		cryptoFlags:  cryptoFlags,
		volName:      strings.TrimSpace(string(rawName)),
		role:         le.Uint16(blk[0x3C4:]),
		encrypted:    encrypted,
		volGroupUUID: vgUUID,
	}, nil
}

func readVerifiedBlock(r io.ReaderAt, bs int64, blockCount, paddr uint64) ([]byte, error) {
	if paddr == 0 {
		return nil, errors.New("apfs: invalid block address 0")
	}
	if blockCount > 0 && paddr >= blockCount {
		return nil, fmt.Errorf("apfs: block %d out of range (%d)", paddr, blockCount)
	}
	blk := make([]byte, bs)
	if _, err := r.ReadAt(blk, int64(paddr)*bs); err != nil {
		return nil, err
	}
	if !verifyChecksum(blk) {
		return nil, fmt.Errorf("apfs: block %d checksum mismatch", paddr)
	}
	return blk, nil
}

// readOMAPTreeRoot reads an omap_phys_t block and returns om_tree_oid (physical paddr).
func readOMAPTreeRoot(r io.ReaderAt, bs int64, blockCount, omapPaddr uint64) (uint64, error) {
	blk, err := readVerifiedBlock(r, bs, blockCount, omapPaddr)
	if err != nil {
		return 0, err
	}
	le := binary.LittleEndian
	if le.Uint32(blk[0x18:])&objTypeMask != objTypeOMAP {
		return 0, fmt.Errorf("apfs: block %d is not an OMAP", omapPaddr)
	}
	treeOID := le.Uint64(blk[0x30:])
	if treeOID == 0 {
		return 0, errors.New("apfs: empty OMAP tree root")
	}
	return treeOID, nil
}

// btNode represents a decoded APFS B-tree node (btree_node_phys_t).
type btNode struct {
	blk        []byte
	flags      uint16
	level      uint16
	nkeys      int
	tocStart   int
	keyBase    int
	valEnd     int
	fixedKSize int
	fixedVSize int
}

func parseBTNode(blk []byte, fixedKSize, fixedVSize int) (*btNode, error) {
	if len(blk) < btreeNodeHeaderSize+btreeInfoSize {
		return nil, errors.New("apfs: short B-tree node")
	}
	le := binary.LittleEndian
	typ := le.Uint32(blk[0x18:]) & objTypeMask
	if typ != objTypeBTree && typ != objTypeBTreeNode {
		return nil, fmt.Errorf("apfs: unexpected B-tree object type %#x", typ)
	}
	flags := le.Uint16(blk[0x20:])
	level := le.Uint16(blk[0x22:])
	nkeys := int(le.Uint32(blk[0x24:]))
	tocOff := int(le.Uint16(blk[0x28:]))
	tocLen := int(le.Uint16(blk[0x2A:]))
	tocStart := btreeNodeHeaderSize + tocOff
	keyBase := tocStart + tocLen
	valEnd := len(blk)
	if flags&btnodeRoot != 0 {
		valEnd -= btreeInfoSize
		info := blk[valEnd:]
		if k := int(le.Uint32(info[8:])); k > 0 {
			fixedKSize = k
		}
		if v := int(le.Uint32(info[12:])); v > 0 {
			fixedVSize = v
		}
	}
	if tocStart < btreeNodeHeaderSize || keyBase > valEnd {
		return nil, errors.New("apfs: corrupt B-tree table space")
	}
	entrySize := 8
	if flags&btnodeFixedKVSize != 0 {
		entrySize = 4
	}
	if nkeys < 0 || tocStart+nkeys*entrySize > keyBase {
		return nil, errors.New("apfs: corrupt B-tree TOC")
	}
	return &btNode{
		blk:        blk,
		flags:      flags,
		level:      level,
		nkeys:      nkeys,
		tocStart:   tocStart,
		keyBase:    keyBase,
		valEnd:     valEnd,
		fixedKSize: fixedKSize,
		fixedVSize: fixedVSize,
	}, nil
}

func (n *btNode) isLeaf() bool { return n.flags&btnodeLeaf != 0 || n.level == 0 }

func (n *btNode) entry(i int) (key, val []byte, err error) {
	if i < 0 || i >= n.nkeys {
		return nil, nil, errors.New("apfs: B-tree entry out of range")
	}
	le := binary.LittleEndian
	if n.flags&btnodeFixedKVSize != 0 {
		off := n.tocStart + 4*i
		kOff := int(le.Uint16(n.blk[off:]))
		vOff := int(le.Uint16(n.blk[off+2:]))
		kLen := n.fixedKSize
		vLen := n.fixedVSize
		if !n.isLeaf() {
			vLen = 8
			if n.flags&btnodeHashed != 0 {
				vLen = 40 // btn_index_node_val_t (8-byte oid + 32-byte hash)
			}
		}
		ks, ke := n.keyBase+kOff, n.keyBase+kOff+kLen
		vs, ve := n.valEnd-vOff, n.valEnd-vOff+vLen
		if ks < n.keyBase || ke > n.valEnd || vs < n.keyBase || ve > n.valEnd {
			return nil, nil, errors.New("apfs: B-tree fixed KV out of bounds")
		}
		return n.blk[ks:ke], n.blk[vs:ve], nil
	}
	off := n.tocStart + 8*i
	kOff := int(le.Uint16(n.blk[off:]))
	kLen := int(le.Uint16(n.blk[off+2:]))
	vOff := int(le.Uint16(n.blk[off+4:]))
	vLen := int(le.Uint16(n.blk[off+6:]))
	ks, ke := n.keyBase+kOff, n.keyBase+kOff+kLen
	vs, ve := n.valEnd-vOff, n.valEnd-vOff+vLen
	if ks < n.keyBase || ke > n.valEnd || vs < n.keyBase || ve > n.valEnd {
		return nil, nil, errors.New("apfs: B-tree variable KV out of bounds")
	}
	return n.blk[ks:ke], n.blk[vs:ve], nil
}

// cmpOMAPKey compares (oidA, xidA) against (oidB, xidB).
func cmpOMAPKey(oidA, xidA, oidB, xidB uint64) int {
	if oidA < oidB {
		return -1
	}
	if oidA > oidB {
		return 1
	}
	if xidA < xidB {
		return -1
	}
	if xidA > xidB {
		return 1
	}
	return 0
}

// lookupOMAP resolves virtual oid at transaction <= maxXID using the OMAP B-tree rooted at treePaddr.
func lookupOMAP(r io.ReaderAt, bs int64, blockCount, treePaddr, targetOID, maxXID uint64) (uint64, error) {
	le := binary.LittleEndian
	paddr := treePaddr
	kSize, vSize := 16, 16
	for depth := 0; depth < maxBTreeDepth; depth++ {
		blk, err := readVerifiedBlock(r, bs, blockCount, paddr)
		if err != nil {
			return 0, err
		}
		node, err := parseBTNode(blk, kSize, vSize)
		if err != nil {
			return 0, err
		}
		kSize, vSize = node.fixedKSize, node.fixedVSize
		if node.nkeys == 0 {
			return 0, fs.ErrNotExist
		}
		// Find last entry with key <= (targetOID, maxXID).
		best := -1
		for i := 0; i < node.nkeys; i++ {
			k, _, err := node.entry(i)
			if err != nil || len(k) < 16 {
				return 0, errors.New("apfs: corrupt OMAP key")
			}
			kOID, kXID := le.Uint64(k[0:8]), le.Uint64(k[8:16])
			if cmpOMAPKey(kOID, kXID, targetOID, maxXID) <= 0 {
				best = i
			} else {
				break
			}
		}
		if best < 0 {
			return 0, fs.ErrNotExist
		}
		k, v, err := node.entry(best)
		if err != nil {
			return 0, err
		}
		if node.isLeaf() {
			if len(k) < 16 || len(v) < 16 {
				return 0, errors.New("apfs: corrupt OMAP leaf entry")
			}
			if le.Uint64(k[0:8]) != targetOID {
				return 0, fs.ErrNotExist
			}
			flags := le.Uint32(v[0:4])
			dst := le.Uint64(v[8:16])
			if flags&omapValDeleted != 0 || dst == 0 {
				return 0, fs.ErrNotExist
			}
			return dst, nil
		}
		if len(v) < 8 {
			return 0, errors.New("apfs: corrupt OMAP index entry")
		}
		paddr = le.Uint64(v[0:8])
	}
	return 0, errors.New("apfs: OMAP B-tree too deep")
}

// readCatalogNode reads a catalog B-tree node (resolving virtual OIDs via the volume OMAP).
func (f *FS) readCatalogNode(oid uint64) ([]byte, error) {
	paddr := oid
	if !f.rootTreeIsPhys {
		var err error
		paddr, err = lookupOMAP(f.r, f.bs, f.blockCount, f.volOMAPTree, oid, f.xid)
		if err != nil {
			return nil, err
		}
	}
	return readVerifiedBlock(f.r, f.bs, f.blockCount, paddr)
}

func parseJKey(k []byte) (objID uint64, recType uint8, ok bool) {
	if len(k) < 8 {
		return 0, 0, false
	}
	v := binary.LittleEndian.Uint64(k[:8])
	return v & objIDMask, uint8(v >> 60), true
}

func cmpJPrefix(aID uint64, aType uint8, bID uint64, bType uint8) int {
	if aID < bID {
		return -1
	}
	if aID > bID {
		return 1
	}
	if aType < bType {
		return -1
	}
	if aType > bType {
		return 1
	}
	return 0
}

type catalogRec struct {
	key []byte
	val []byte
}

// scanCatalog collects all leaf records whose (obj_id, obj_type) equals (targetID, targetType).
func (f *FS) scanCatalog(targetID uint64, targetType uint8) ([]catalogRec, error) {
	var out []catalogRec
	if err := f.scanCatalogNode(f.rootTreeOID, 0, targetID, targetType, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (f *FS) scanCatalogNode(oid uint64, depth int, targetID uint64, targetType uint8, out *[]catalogRec) error {
	if depth >= maxBTreeDepth {
		return errors.New("apfs: catalog B-tree too deep")
	}
	blk, err := f.readCatalogNode(oid)
	if err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(blk[0x18:])&objEncryptedFlag != 0 {
		return ErrEncrypted
	}
	node, err := parseBTNode(blk, 0, 0)
	if err != nil {
		return err
	}
	if node.nkeys == 0 {
		return nil
	}
	if node.isLeaf() {
		for i := 0; i < node.nkeys; i++ {
			k, v, err := node.entry(i)
			if err != nil {
				return err
			}
			id, typ, ok := parseJKey(k)
			if !ok {
				continue
			}
			c := cmpJPrefix(id, typ, targetID, targetType)
			if c < 0 {
				continue
			}
			if c > 0 {
				break
			}
			// Copy key/val slices so caller doesn't retain the whole block.
			kc := append([]byte(nil), k...)
			vc := append([]byte(nil), v...)
			*out = append(*out, catalogRec{key: kc, val: vc})
		}
		return nil
	}

	// Internal node: descend into every child i whose key range [K[i], K[i+1]) can overlap (targetID, targetType).
	le := binary.LittleEndian
	for i := 0; i < node.nkeys; i++ {
		k, v, err := node.entry(i)
		if err != nil {
			return err
		}
		id, typ, ok := parseJKey(k)
		if !ok {
			continue
		}
		if cmpJPrefix(id, typ, targetID, targetType) > 0 {
			break
		}
		if i+1 < node.nkeys {
			nk, _, err := node.entry(i + 1)
			if err != nil {
				return err
			}
			nid, ntyp, nok := parseJKey(nk)
			if nok && cmpJPrefix(nid, ntyp, targetID, targetType) < 0 {
				continue
			}
		}
		if len(v) < 8 {
			return errors.New("apfs: corrupt catalog index value")
		}
		childOID := le.Uint64(v[:8])
		if err := f.scanCatalogNode(childOID, depth+1, targetID, targetType, out); err != nil {
			return err
		}
	}
	return nil
}

type inodeNode struct {
	f         *FS
	ino       uint64
	privateID uint64
	name      string
	mode      uint16
	size      int64
	modTime   time.Time
}

func (f *FS) lookupInode(ino uint64, name string) (*inodeNode, error) {
	recs, err := f.scanCatalog(ino, RecTypeInode)
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, fs.ErrNotExist
	}
	v := recs[0].val
	if len(v) < 0x5C {
		return nil, fmt.Errorf("apfs: short inode %d", ino)
	}
	le := binary.LittleEndian
	privateID := le.Uint64(v[0x08:])
	if privateID == 0 {
		privateID = ino
	}
	modNS := int64(le.Uint64(v[0x18:]))
	mode := le.Uint16(v[0x50:])
	size := int64(le.Uint64(v[0x54:])) // uncompressed_size fallback

	// Parse extended fields (xf_blob_t) at 0x5C for INO_EXT_TYPE_DSTREAM.
	if len(v) >= 0x60 {
		numExts := int(le.Uint16(v[0x5C:]))
		hdrEnd := 0x60 + 4*numExts
		if hdrEnd <= len(v) {
			dataOff := hdrEnd
			for i := 0; i < numExts; i++ {
				xType := v[0x60+4*i]
				xSize := int(le.Uint16(v[0x60+4*i+2:]))
				if dataOff+xSize > len(v) {
					break
				}
				if xType == inoExtTypeDStream && xSize >= 8 {
					size = int64(le.Uint64(v[dataOff:]))
				}
				dataOff += (xSize + 7) &^ 7
			}
		}
	}
	if mode&0xF000 == 0x4000 {
		size = 0
	}
	var modTime time.Time
	if modNS > 0 {
		modTime = time.Unix(0, modNS).UTC()
	}
	return &inodeNode{
		f:         f,
		ino:       ino,
		privateID: privateID,
		name:      name,
		mode:      mode,
		size:      size,
		modTime:   modTime,
	}, nil
}

func (n *inodeNode) Info() (fs.FileInfo, error) { return inodeInfo{n}, nil }

type fileExtent struct {
	logicalAddr uint64
	length      uint64
	physBlock   uint64
}

func (n *inodeNode) extents() ([]fileExtent, error) {
	recs, err := n.f.scanCatalog(n.privateID, RecTypeFileExtent)
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	exts := make([]fileExtent, 0, len(recs))
	for _, r := range recs {
		if len(r.key) < 16 || len(r.val) < 16 {
			continue
		}
		logical := le.Uint64(r.key[8:16])
		length := le.Uint64(r.val[0:8]) & 0x00FFFFFFFFFFFFFF
		phys := le.Uint64(r.val[8:16])
		if length == 0 {
			continue
		}
		exts = append(exts, fileExtent{
			logicalAddr: logical,
			length:      length,
			physBlock:   phys,
		})
	}
	sort.Slice(exts, func(i, j int) bool { return exts[i].logicalAddr < exts[j].logicalAddr })
	return exts, nil
}

func (n *inodeNode) ReadAt(p []byte, off int64) (int, error) {
	if off >= n.size {
		return 0, io.EOF
	}
	short := false
	if rest := n.size - off; int64(len(p)) > rest {
		p, short = p[:rest], true
	}
	exts, err := n.extents()
	if err != nil {
		return 0, err
	}
	done := 0
	for done < len(p) {
		pos := uint64(off + int64(done))
		// Find extent covering pos, or next extent after pos for sparse holes.
		var cur *fileExtent
		var nextStart uint64 = ^uint64(0)
		for i := range exts {
			e := &exts[i]
			if pos >= e.logicalAddr && pos < e.logicalAddr+e.length {
				cur = e
				break
			}
			if e.logicalAddr > pos && e.logicalAddr < nextStart {
				nextStart = e.logicalAddr
			}
		}
		if cur == nil {
			// Sparse hole until nextStart or end of request.
			holeLen := uint64(len(p) - done)
			if nextStart != ^uint64(0) && nextStart-pos < holeLen {
				holeLen = nextStart - pos
			}
			clear(p[done : done+int(holeLen)])
			done += int(holeLen)
			continue
		}
		inExt := pos - cur.logicalAddr
		avail := cur.length - inExt
		chunkLen := uint64(len(p) - done)
		if avail < chunkLen {
			chunkLen = avail
		}
		chunk := p[done : done+int(chunkLen)]
		if cur.physBlock == 0 {
			clear(chunk)
		} else {
			diskOff := int64(cur.physBlock)*n.f.bs + int64(inExt)
			if _, err := n.f.r.ReadAt(chunk, diskOff); err != nil {
				return done, err
			}
		}
		done += int(chunkLen)
	}
	if short {
		return done, io.EOF
	}
	return done, nil
}

func parseDirRecName(k []byte) (string, bool) {
	le := binary.LittleEndian
	// Modern APFS hashed key: j_drec_hashed_key_t (8-byte hdr + 4-byte name_len_and_hash + name).
	if len(k) >= 12 {
		nameLen := int(le.Uint32(k[8:12]) & 0x3FF)
		if nameLen > 0 && 12+nameLen == len(k) {
			return strings.TrimRight(string(k[12:12+nameLen]), "\x00"), true
		}
	}
	// Legacy unhashed key: j_drec_key_t (8-byte hdr + 2-byte name_len + name).
	if len(k) >= 10 {
		nameLen := int(le.Uint16(k[8:10]))
		if nameLen > 0 && 10+nameLen == len(k) {
			return strings.TrimRight(string(k[10:10+nameLen]), "\x00"), true
		}
	}
	return "", false
}

func (n *inodeNode) ReadDir() ([]rofs.Node, error) {
	if n.mode&0xF000 != 0x4000 {
		return nil, errors.New("apfs: not a directory")
	}
	recs, err := n.f.scanCatalog(n.ino, RecTypeDirRec)
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	out := make([]rofs.Node, 0, len(recs))
	for _, r := range recs {
		name, ok := parseDirRecName(r.key)
		if !ok || name == "" || name == "." || name == ".." || len(r.val) < 18 {
			continue
		}
		fileID := le.Uint64(r.val[0:8])
		child, err := n.f.lookupInode(fileID, name)
		if err != nil {
			continue
		}
		out = append(out, child)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].(*inodeNode).name < out[j].(*inodeNode).name
	})
	return out, nil
}

func (n *inodeNode) Readlink() (string, error) {
	recs, err := n.f.scanCatalog(n.ino, RecTypeXattr)
	if err != nil {
		return "", err
	}
	le := binary.LittleEndian
	for _, r := range recs {
		if len(r.key) < 10 || len(r.val) < 4 {
			continue
		}
		nLen := int(le.Uint16(r.key[8:10]))
		if 10+nLen > len(r.key) {
			continue
		}
		xname := strings.TrimRight(string(r.key[10:10+nLen]), "\x00")
		if xname != "com.apple.fs.symlink" {
			continue
		}
		flags := le.Uint16(r.val[0:2])
		dLen := int(le.Uint16(r.val[2:4]))
		if flags&xattrDataEmbedded != 0 && 4+dLen <= len(r.val) {
			return strings.TrimRight(string(r.val[4:4+dLen]), "\x00"), nil
		}
	}
	return "", fs.ErrNotExist
}

type inodeInfo struct{ n *inodeNode }

func (i inodeInfo) Name() string { return i.n.name }
func (i inodeInfo) Size() int64  { return i.n.size }
func (i inodeInfo) Mode() fs.FileMode {
	perm := fs.FileMode(i.n.mode & 0o777)
	switch i.n.mode & 0xF000 {
	case 0x4000:
		return fs.ModeDir | perm
	case 0xA000:
		return fs.ModeSymlink | perm
	case 0x8000:
		return perm
	default:
		return fs.ModeIrregular | perm
	}
}
func (i inodeInfo) ModTime() time.Time { return i.n.modTime }
func (i inodeInfo) IsDir() bool        { return i.n.mode&0xF000 == 0x4000 }
func (i inodeInfo) Sys() any           { return nil }
