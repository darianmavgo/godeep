// Package btrfs implements a pure-Go (CGO_ENABLED=0) read-only Btrfs filesystem
// reader exposing Btrfs volumes and subvolumes as io/fs.FS (including StatFS,
// ReadDirFS, ReadFileFS, and ReadLinkFS).
//
// It validates superblock and B-tree checksums (CRC32C, xxHash64, SHA-256,
// BLAKE2b-256), falls back across backup superblock mirrors, bootstraps chunk
// translation from sys_chunk_array and loads the full Chunk Tree (SINGLE, DUP,
// RAID0, RAID1, RAID10, RAID1C3, RAID1C4), resolves subvolumes via Root Tree
// ROOT_ITEM/ROOT_REF entries and transparent directory traversal, and decodes
// inline, regular, sparse, preallocated, and compressed (zlib, LZO, zstd) file
// extents.
package btrfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math/bits"
	"path"
	"sort"
	"strings"
	"sync"

	"golang.org/x/crypto/blake2b"

	"godeep/fs/rofs"
)

// Compile-time interface assertions.
var (
	_ fs.FS         = (*FS)(nil)
	_ fs.StatFS     = (*FS)(nil)
	_ fs.ReadDirFS  = (*FS)(nil)
	_ fs.ReadFileFS = (*FS)(nil)
	_ fs.ReadLinkFS = (*FS)(nil)
)

// Btrfs superblock constants and mirror byte offsets.
const (
	SuperblockSize = 4096

	PrimarySuperOffset = 0x10000      // 64 KiB
	Mirror1SuperOffset = 0x4000000    // 64 MiB
	Mirror2SuperOffset = 0x4000000000 // 256 GiB

	maxSysChunkArraySize  = 2048
	maxNodeCacheEntries   = 512
	maxExtentCacheEntries = 16
	maxSymlinkDepth       = 16
)

// Btrfs on-disk superblock magic at offset 0x40.
var SuperblockMagic = [8]byte{'_', 'B', 'H', 'R', 'f', 'S', '_', 'M'}

// Btrfs checksum algorithm identifiers (btrfs_super_block.csum_type at 0xC4).
const (
	CsumTypeCRC32C  uint16 = 0
	CsumTypeXXHash  uint16 = 1
	CsumTypeSHA256  uint16 = 2
	CsumTypeBLAKE2b uint16 = 3
)

var superblockOffsets = [...]int64{
	PrimarySuperOffset,
	Mirror1SuperOffset,
	Mirror2SuperOffset,
}

var castagnoliTable = crc32.MakeTable(crc32.Castagnoli)

// ChecksumCRC32C computes the Btrfs CRC32C checksum (Castagnoli CRC-32C with
// initial ~0 and final bitwise inversion, stored little-endian in csum[0:4]).
func ChecksumCRC32C(data []byte) uint32 {
	return crc32.Checksum(data, castagnoliTable)
}

// verifyChecksum checks stored (32 bytes) against data using Btrfs csumType.
func verifyChecksum(csumType uint16, stored, data []byte) bool {
	if len(stored) < 32 {
		return false
	}
	switch csumType {
	case CsumTypeCRC32C:
		want := binary.LittleEndian.Uint32(stored[0:4])
		return ChecksumCRC32C(data) == want
	case CsumTypeXXHash:
		want := binary.LittleEndian.Uint64(stored[0:8])
		return xxhash64(data) == want
	case CsumTypeSHA256:
		sum := sha256.Sum256(data)
		return bytes.Equal(stored[0:32], sum[:])
	case CsumTypeBLAKE2b:
		sum := blake2b.Sum256(data)
		return bytes.Equal(stored[0:32], sum[:])
	default:
		return false
	}
}

// xxhash64 computes XXH64 with seed 0 (used by Btrfs CsumTypeXXHash = 1).
func xxhash64(data []byte) uint64 {
	const (
		prime1 uint64 = 0x9E3779B185EBCA87
		prime2 uint64 = 0xC2B2AE3D27D4EB4F
		prime3 uint64 = 0x165667B19E3779F9
		prime4 uint64 = 0x85EBCA77C2B2AE63
		prime5 uint64 = 0x27D4EB2F165667C5
	)
	round := func(acc, lane uint64) uint64 {
		acc += lane * prime2
		acc = bits.RotateLeft64(acc, 31)
		return acc * prime1
	}
	mergeRound := func(acc, val uint64) uint64 {
		val = round(0, val)
		acc ^= val
		return acc*prime1 + prime4
	}

	le := binary.LittleEndian
	n := len(data)
	var h uint64
	i := 0
	if n >= 32 {
		v1 := prime1
		v1 += prime2
		v2 := prime2
		var v3 uint64
		v4 := ^prime1 + 1 // -prime1
		for ; i+32 <= n; i += 32 {
			v1 = round(v1, le.Uint64(data[i:]))
			v2 = round(v2, le.Uint64(data[i+8:]))
			v3 = round(v3, le.Uint64(data[i+16:]))
			v4 = round(v4, le.Uint64(data[i+24:]))
		}
		h = bits.RotateLeft64(v1, 1) + bits.RotateLeft64(v2, 7) +
			bits.RotateLeft64(v3, 12) + bits.RotateLeft64(v4, 18)
		h = mergeRound(h, v1)
		h = mergeRound(h, v2)
		h = mergeRound(h, v3)
		h = mergeRound(h, v4)
	} else {
		h = prime5
	}
	h += uint64(n)
	for ; i+8 <= n; i += 8 {
		k1 := round(0, le.Uint64(data[i:]))
		h ^= k1
		h = bits.RotateLeft64(h, 27)*prime1 + prime4
	}
	for ; i+4 <= n; i += 4 {
		h ^= uint64(le.Uint32(data[i:])) * prime1
		h = bits.RotateLeft64(h, 23)*prime2 + prime3
	}
	for ; i < n; i++ {
		h ^= uint64(data[i]) * prime5
		h = bits.RotateLeft64(h, 11) * prime1
	}
	h ^= h >> 33
	h *= prime2
	h ^= h >> 29
	h *= prime3
	h ^= h >> 32
	return h
}

// superblock holds parsed fields from struct btrfs_super_block.
type superblock struct {
	fsid              [16]byte
	metadataUUID      [16]byte
	bytenr            uint64
	flags             uint64
	generation        uint64
	root              uint64
	chunkRoot         uint64
	rootDirObjectID   uint64
	sectorSize        uint32
	nodeSize          uint32
	sysChunkArraySize uint32
	incompatFlags     uint64
	csumType          uint16
	rootLevel         uint8
	chunkRootLevel    uint8
	label             string
	sysChunkArray     []byte
}

func isPowerOf2(v uint32) bool {
	return v != 0 && v&(v-1) == 0
}

func parseSuperblock(raw []byte, expectedBytenr uint64) (*superblock, error) {
	if len(raw) < SuperblockSize {
		return nil, errors.New("btrfs: short superblock")
	}
	if !bytes.Equal(raw[0x40:0x48], SuperblockMagic[:]) {
		return nil, errors.New("btrfs: missing _BHRfS_M magic")
	}
	le := binary.LittleEndian
	bytenr := le.Uint64(raw[0x30:0x38])
	if bytenr != expectedBytenr {
		return nil, fmt.Errorf("btrfs: superblock bytenr %#x does not match offset %#x", bytenr, expectedBytenr)
	}
	csumType := le.Uint16(raw[0xC4:0xC6])
	if !verifyChecksum(csumType, raw[0x00:0x20], raw[0x20:SuperblockSize]) {
		return nil, fmt.Errorf("btrfs: superblock checksum mismatch (type %d)", csumType)
	}
	sectorSize := le.Uint32(raw[0x90:0x94])
	nodeSize := le.Uint32(raw[0x94:0x98])
	if !isPowerOf2(sectorSize) || sectorSize < 4096 || sectorSize > 65536 {
		return nil, fmt.Errorf("btrfs: invalid sectorsize %d", sectorSize)
	}
	if !isPowerOf2(nodeSize) || nodeSize < 4096 || nodeSize > 65536 {
		return nil, fmt.Errorf("btrfs: invalid nodesize %d", nodeSize)
	}
	sysChunkSize := le.Uint32(raw[0xA0:0xA4])
	if sysChunkSize > maxSysChunkArraySize {
		return nil, fmt.Errorf("btrfs: invalid sys_chunk_array_size %d", sysChunkSize)
	}

	rawLabel := raw[0x12B:0x22B]
	if nul := bytes.IndexByte(rawLabel, 0); nul >= 0 {
		rawLabel = rawLabel[:nul]
	}

	sb := &superblock{
		bytenr:            bytenr,
		flags:             le.Uint64(raw[0x38:0x40]),
		generation:        le.Uint64(raw[0x48:0x50]),
		root:              le.Uint64(raw[0x50:0x58]),
		chunkRoot:         le.Uint64(raw[0x58:0x60]),
		rootDirObjectID:   le.Uint64(raw[0x80:0x88]),
		sectorSize:        sectorSize,
		nodeSize:          nodeSize,
		sysChunkArraySize: sysChunkSize,
		incompatFlags:     le.Uint64(raw[0xBC:0xC4]),
		csumType:          csumType,
		rootLevel:         raw[0xC6],
		chunkRootLevel:    raw[0xC7],
		label:             string(rawLabel),
		sysChunkArray:     append([]byte(nil), raw[0x32B:0x32B+sysChunkSize]...),
	}
	copy(sb.fsid[:], raw[0x20:0x30])
	copy(sb.metadataUUID[:], raw[0x23B:0x24B])
	return sb, nil
}

// loadSuperblock checks the primary superblock and backup mirrors, returning
// the valid superblock with the highest generation.
func loadSuperblock(r io.ReaderAt) (*superblock, error) {
	var best *superblock
	var firstErr error
	buf := make([]byte, SuperblockSize)
	for _, off := range superblockOffsets {
		n, err := r.ReadAt(buf, off)
		if err != nil && n < SuperblockSize {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		sb, err := parseSuperblock(buf, uint64(off))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if best == nil || sb.generation > best.generation {
			best = sb
		}
	}
	if best == nil {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New("btrfs: no valid superblock found")
	}
	return best, nil
}

type extentCacheKey struct {
	diskBytenr   uint64
	diskNumBytes uint64
	compression  uint8
}

// volume holds immutable filesystem metadata and concurrency-safe caches shared
// across a mounted Btrfs FS and any subvolume FS handles opened from it.
type volume struct {
	r               io.ReaderAt
	sb              *superblock
	chunks          []chunkEntry
	defaultSubvolID uint64

	mu        sync.Mutex
	nodeCache map[uint64][]byte
	nodeOrder []uint64
	extCache  map[extentCacheKey][]byte
	extOrder  []extentCacheKey
	rootCache map[uint64]rootItem
}

func openVolume(r io.ReaderAt) (*volume, error) {
	sb, err := loadSuperblock(r)
	if err != nil {
		return nil, err
	}
	sysChunks, err := parseSysChunkArray(sb.sysChunkArray)
	if err != nil {
		return nil, err
	}
	if len(sysChunks) == 0 {
		return nil, errors.New("btrfs: empty sys_chunk_array")
	}
	v := &volume{
		r:         r,
		sb:        sb,
		chunks:    sysChunks,
		nodeCache: make(map[uint64][]byte, 64),
		extCache:  make(map[extentCacheKey][]byte, maxExtentCacheEntries),
		rootCache: make(map[uint64]rootItem, 16),
	}
	if err := v.loadChunkTree(); err != nil {
		return nil, fmt.Errorf("btrfs: load chunk tree: %w", err)
	}
	v.defaultSubvolID = v.lookupDefaultSubvolID()
	return v, nil
}

// FS is a read-only Btrfs filesystem or subvolume implementing io/fs.FS,
// fs.StatFS, fs.ReadDirFS, fs.ReadFileFS, and fs.ReadLinkFS.
type FS struct {
	rofs.FS
	vol      *volume
	subvolID uint64
	treeRoot uint64
	rootDir  uint64
}

// Probe reports whether r contains a valid Btrfs superblock (checking primary
// and backup mirror offsets).
func Probe(r io.ReaderAt) bool {
	_, err := loadSuperblock(r)
	return err == nil
}

// Identify detects a Btrfs filesystem on r and returns its volume label.
func Identify(r io.ReaderAt) (label string, ok bool) {
	sb, err := loadSuperblock(r)
	if err != nil {
		return "", false
	}
	return sb.label, true
}

// Open mounts the Btrfs filesystem on r read-only.
//
// It opens the filesystem's default subvolume (from the Root Tree's "default"
// DIR_ITEM when present, otherwise FSTreeObjectID = 5). When opened on the
// top-level tree (subvolid 5), child subvolumes are traversed transparently as
// ordinary directories, and named subvolumes can also be opened directly with
// Subvol or OpenSubvol.
func Open(r io.ReaderAt) (*FS, error) {
	v, err := openVolume(r)
	if err != nil {
		return nil, err
	}
	f, err := v.mountSubvolID(v.defaultSubvolID)
	if err != nil && v.defaultSubvolID != FSTreeObjectID {
		return v.mountSubvolID(FSTreeObjectID)
	}
	return f, err
}

// OpenSubvol mounts a named Btrfs subvolume (e.g. "@", "@home", "@log", "@pkg",
// with or without leading "/") from r read-only. Passing "" or "/" opens the
// top-level FS tree (subvolid 5).
func OpenSubvol(r io.ReaderAt, name string) (*FS, error) {
	v, err := openVolume(r)
	if err != nil {
		return nil, err
	}
	return v.mountSubvolName(name)
}

// OpenSubvolID mounts a specific Btrfs subvolume by numeric object ID (e.g. 5
// for the top-level FS tree, or 256+ for user subvolumes).
func OpenSubvolID(r io.ReaderAt, id uint64) (*FS, error) {
	v, err := openVolume(r)
	if err != nil {
		return nil, err
	}
	return v.mountSubvolID(id)
}

func (v *volume) mountSubvolID(id uint64) (*FS, error) {
	ri, err := v.lookupRootItem(id)
	if err != nil {
		return nil, err
	}
	// Verify root inode is readable upfront.
	if _, err := v.lookupInode(ri.subvolID, ri.bytenr, ri.rootDirID, "."); err != nil {
		return nil, fmt.Errorf("btrfs: subvolume %d root inode: %w", id, err)
	}
	f := &FS{
		vol:      v,
		subvolID: ri.subvolID,
		treeRoot: ri.bytenr,
		rootDir:  ri.rootDirID,
	}
	f.FS = rofs.FS{
		Root: func() (rofs.Node, error) {
			return f.rootNode()
		},
	}
	return f, nil
}

func (v *volume) mountSubvolName(name string) (*FS, error) {
	clean := strings.Trim(name, "/")
	if clean == "" || clean == "." {
		return v.mountSubvolID(FSTreeObjectID)
	}
	subs, err := v.discoverSubvolumes()
	if err != nil {
		return nil, err
	}
	if id, ok := subs[clean]; ok {
		return v.mountSubvolID(id)
	}
	// Fallback: walk from FS_TREE_OBJECTID (5) in case subvolume is linked
	// via directory entries without ROOT_REF.
	top, err := v.mountSubvolID(FSTreeObjectID)
	if err == nil {
		if n, err := top.walk(clean, true); err == nil && n.treeID != FSTreeObjectID {
			return v.mountSubvolID(n.treeID)
		}
	}
	return nil, &fs.PathError{Op: "subvol", Path: name, Err: fs.ErrNotExist}
}

// Type returns "btrfs".
func (f *FS) Type() string { return "btrfs" }

// Label returns the Btrfs filesystem volume label.
func (f *FS) Label() string { return f.vol.sb.label }

// SubvolID returns the numeric subvolume object ID currently mounted by f.
func (f *FS) SubvolID() uint64 { return f.subvolID }

// DefaultSubvolID returns the filesystem's default subvolume object ID.
func (f *FS) DefaultSubvolID() uint64 { return f.vol.defaultSubvolID }

// Subvolumes returns the sorted list of named subvolumes discovered in the
// Btrfs filesystem (relative to the top-level FS tree, e.g. "@", "@home").
func (f *FS) Subvolumes() ([]string, error) {
	subs, err := f.vol.discoverSubvolumes()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(subs))
	for name := range subs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// Subvol returns a new *FS rooted at the named subvolume (e.g. "@", "@home",
// with or without leading "/"), sharing the underlying parsed metadata and
// block caches. Passing "" or "/" returns the top-level FS tree (subvolid 5).
func (f *FS) Subvol(name string) (*FS, error) {
	return f.vol.mountSubvolName(name)
}

func (f *FS) rootNode() (*inodeNode, error) {
	return f.vol.lookupInode(f.subvolID, f.treeRoot, f.rootDir, ".")
}

// walk resolves name from f's root directory using O(log N) DIR_ITEM lookups
// (with DIR_INDEX fallback). If followLast is true, a trailing symlink is
// followed; if false, the symlink node itself is returned.
func (f *FS) walk(name string, followLast bool) (*inodeNode, error) {
	root, err := f.rootNode()
	if err != nil {
		return nil, err
	}
	if name == "." {
		return root, nil
	}
	todo := splitPath(name)
	var stack []*inodeNode
	cur := root
	links := 0

	for len(todo) > 0 {
		el := todo[0]
		todo = todo[1:]
		switch el {
		case ".":
			continue
		case "..":
			if len(stack) == 0 {
				return nil, errors.New("path leaves the filesystem")
			}
			cur, stack = stack[len(stack)-1], stack[:len(stack)-1]
			continue
		}
		next, err := cur.lookupChild(el)
		if err != nil {
			return nil, err
		}
		if next.mode&0xF000 == 0xA000 && (len(todo) > 0 || followLast) {
			links++
			if links > maxSymlinkDepth {
				return nil, errors.New("too many levels of symbolic links")
			}
			target, err := next.Readlink()
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(target, "/") {
				cur, stack = root, nil
			}
			todo = append(splitPath(target), todo...)
			continue
		}
		stack = append(stack, cur)
		cur = next
	}

	cp := *cur
	cp.name = path.Base(name)
	return &cp, nil
}

func splitPath(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Open opens the named file or directory, following symlinks.
func (f *FS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.walk(name, true)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return rofs.FS{Root: func() (rofs.Node, error) { return n, nil }}.Open(".")
}

// Stat returns FileInfo describing the named file or directory, following symlinks.
func (f *FS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.walk(name, true)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return n.Info()
}

// Lstat returns FileInfo describing the named file, directory, or symlink
// without following a trailing symbolic link (implementing fs.ReadLinkFS).
func (f *FS) Lstat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.walk(name, false)
	if err != nil {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: err}
	}
	return n.Info()
}

// ReadLink returns the destination of the named symbolic link (implementing
// fs.ReadLinkFS).
func (f *FS) ReadLink(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.walk(name, false)
	if err != nil {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: err}
	}
	if n.mode&0xF000 != 0xA000 {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
	}
	target, err := n.Readlink()
	if err != nil {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: err}
	}
	return target, nil
}

// ReadDir reads the named directory and returns sorted directory entries.
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	n, err := f.walk(name, true)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	if n.mode&0xF000 != 0x4000 {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	kids, err := n.ReadDir()
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	ents := make([]fs.DirEntry, 0, len(kids))
	for _, k := range kids {
		ki, err := k.Info()
		if err != nil {
			return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
		}
		ents = append(ents, fs.FileInfoToDirEntry(ki))
	}
	return ents, nil
}

// ReadFile reads the named file and returns its contents.
func (f *FS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrInvalid}
	}
	file, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}
