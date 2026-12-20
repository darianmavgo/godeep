package btrfs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"sort"
	"time"

	"godeep/fs/rofs"
)

// Well-known Btrfs object IDs (uapi/linux/btrfs_tree.h).
const (
	RootTreeObjectID        uint64 = 1
	EmptySubvolDirObjectID  uint64 = 2
	ExtentTreeObjectID      uint64 = 2
	ChunkTreeObjectID       uint64 = 3
	DevTreeObjectID     uint64 = 4
	FSTreeObjectID      uint64 = 5
	RootTreeDirObjectID uint64 = 6
	FirstFreeObjectID   uint64 = 256
	FirstChunkTreeOID   uint64 = 256
)

// Btrfs B-tree item key types (uapi/linux/btrfs_tree.h).
const (
	KeyTypeInodeItem   uint8 = 1
	KeyTypeInodeRef    uint8 = 12
	KeyTypeDirItem     uint8 = 84
	KeyTypeDirIndex    uint8 = 96
	KeyTypeExtentData  uint8 = 108
	KeyTypeRootItem    uint8 = 132
	KeyTypeRootBackref uint8 = 144
	KeyTypeRootRef     uint8 = 156
	KeyTypeChunkItem   uint8 = 228
)

// Btrfs file extent types (btrfs_file_extent_item.type).
const (
	ExtentInline   uint8 = 0
	ExtentRegular  uint8 = 1
	ExtentPrealloc uint8 = 2
)

// Btrfs chunk block-group profile flags (btrfs_chunk.type).
const (
	blockGroupRAID0   uint64 = 1 << 3
	blockGroupRAID1   uint64 = 1 << 4
	blockGroupDUP     uint64 = 1 << 5
	blockGroupRAID10  uint64 = 1 << 6
	blockGroupRAID5   uint64 = 1 << 7
	blockGroupRAID6   uint64 = 1 << 8
	blockGroupRAID1C3 uint64 = 1 << 9
	blockGroupRAID1C4 uint64 = 1 << 10

	blockGroupProfileMask = blockGroupRAID0 | blockGroupRAID1 | blockGroupDUP |
		blockGroupRAID10 | blockGroupRAID5 | blockGroupRAID6 |
		blockGroupRAID1C3 | blockGroupRAID1C4
)

// Btrfs on-disk structure sizes.
const (
	diskKeySize      = 17
	nodeHeaderSize   = 101
	keyPtrSize       = 33
	leafItemSize     = 25
	chunkHeaderSize  = 48
	stripeSize       = 32
	inodeItemSize    = 160
	dirItemHdrSize   = 30
	rootItemV0Size   = 239
	rootRefHdrSize   = 18
	extentDataHdrLen = 21
	extentDataRegLen = 53
	maxBTreeDepth    = 8
)

// Btrfs superblock incompat flags.
const (
	incompatMetadataUUID uint64 = 1 << 17
)

var errWalkStop = errors.New("btrfs: stop walk")

// diskKey represents a 17-byte on-disk btrfs_disk_key.
type diskKey struct {
	objectID uint64
	typ      uint8
	offset   uint64
}

func parseDiskKey(b []byte) diskKey {
	le := binary.LittleEndian
	return diskKey{
		objectID: le.Uint64(b[0:8]),
		typ:      b[8],
		offset:   le.Uint64(b[9:17]),
	}
}

func cmpKey(a, b diskKey) int {
	if a.objectID < b.objectID {
		return -1
	}
	if a.objectID > b.objectID {
		return 1
	}
	if a.typ < b.typ {
		return -1
	}
	if a.typ > b.typ {
		return 1
	}
	if a.offset < b.offset {
		return -1
	}
	if a.offset > b.offset {
		return 1
	}
	return 0
}

// btrfsNameHash computes Linux's btrfs_name_hash(name) = crc32c_le(~1, name)
// (Castagnoli CRC-32C seeded with ~1 without final inversion).
func btrfsNameHash(name string) uint64 {
	return uint64(^crc32.Update(1, castagnoliTable, []byte(name)))
}

// chunkStripe represents one 32-byte btrfs_stripe.
type chunkStripe struct {
	devID  uint64
	offset uint64
}

// chunkEntry represents one logical-to-physical mapping entry.
type chunkEntry struct {
	logical    uint64
	length     uint64
	stripeLen  uint64
	typ        uint64
	numStripes uint16
	subStripes uint16
	stripes    []chunkStripe
}

func parseChunkItem(logical uint64, data []byte) (chunkEntry, int, error) {
	if len(data) < chunkHeaderSize {
		return chunkEntry{}, 0, errors.New("btrfs: short chunk header")
	}
	le := binary.LittleEndian
	c := chunkEntry{
		logical:    logical,
		length:     le.Uint64(data[0x00:0x08]),
		stripeLen:  le.Uint64(data[0x10:0x18]),
		typ:        le.Uint64(data[0x18:0x20]),
		numStripes: le.Uint16(data[0x2C:0x2E]),
		subStripes: le.Uint16(data[0x2E:0x30]),
	}
	if c.numStripes == 0 || c.length == 0 {
		return chunkEntry{}, 0, errors.New("btrfs: empty chunk")
	}
	total := chunkHeaderSize + int(c.numStripes)*stripeSize
	if len(data) < total {
		return chunkEntry{}, 0, errors.New("btrfs: truncated chunk stripes")
	}
	c.stripes = make([]chunkStripe, c.numStripes)
	for i := 0; i < int(c.numStripes); i++ {
		off := chunkHeaderSize + i*stripeSize
		c.stripes[i] = chunkStripe{
			devID:  le.Uint64(data[off : off+8]),
			offset: le.Uint64(data[off+8 : off+16]),
		}
	}
	return c, total, nil
}

// parseSysChunkArray parses bootstrap system chunks from superblock.sys_chunk_array.
func parseSysChunkArray(buf []byte) ([]chunkEntry, error) {
	var chunks []chunkEntry
	pos := 0
	for pos < len(buf) {
		if pos+diskKeySize > len(buf) {
			return nil, errors.New("btrfs: truncated key in sys_chunk_array")
		}
		key := parseDiskKey(buf[pos : pos+diskKeySize])
		pos += diskKeySize
		if key.typ != KeyTypeChunkItem {
			return nil, fmt.Errorf("btrfs: unexpected key type %d in sys_chunk_array", key.typ)
		}
		c, consumed, err := parseChunkItem(key.offset, buf[pos:])
		if err != nil {
			return nil, err
		}
		pos += consumed
		chunks = append(chunks, c)
	}
	sortChunks(chunks)
	return chunks, nil
}

func sortChunks(chunks []chunkEntry) {
	sort.Slice(chunks, func(i, j int) bool {
		return chunks[i].logical < chunks[j].logical
	})
}

// findChunk locates the chunk containing logical address addr.
func findChunk(chunks []chunkEntry, addr uint64) (*chunkEntry, bool) {
	idx := sort.Search(len(chunks), func(i int) bool {
		return chunks[i].logical+chunks[i].length > addr
	})
	if idx < len(chunks) && addr >= chunks[idx].logical && addr < chunks[idx].logical+chunks[idx].length {
		return &chunks[idx], true
	}
	return nil, false
}

// mapChunkMirror maps a logical address inside chunk c to a physical byte offset
// and the maximum contiguous byte length available in that stripe/chunk.
// mirror selects which replica to read (0 = primary, 1+ = backup mirror for DUP/RAID1/RAID10).
func mapChunkMirror(c *chunkEntry, addr uint64, mirror int) (phys uint64, maxLen uint64, ok bool) {
	if addr < c.logical || addr >= c.logical+c.length || len(c.stripes) == 0 {
		return 0, 0, false
	}
	off := addr - c.logical
	remain := c.length - off
	profile := c.typ & blockGroupProfileMask

	switch profile {
	case 0, blockGroupDUP, blockGroupRAID1, blockGroupRAID1C3, blockGroupRAID1C4:
		if mirror >= len(c.stripes) {
			return 0, 0, false
		}
		return c.stripes[mirror].offset + off, remain, true

	case blockGroupRAID0:
		if mirror > 0 {
			return 0, 0, false
		}
		sl := c.stripeLen
		if sl == 0 {
			return 0, 0, false
		}
		nStripes := uint64(c.numStripes)
		stripeNr := off / sl
		stripeOff := off % sl
		stripeIdx := stripeNr % nStripes
		physOff := c.stripes[stripeIdx].offset + (stripeNr/nStripes)*sl + stripeOff
		avail := sl - stripeOff
		if avail > remain {
			avail = remain
		}
		return physOff, avail, true

	case blockGroupRAID10:
		sl := c.stripeLen
		sub := uint64(c.subStripes)
		if sl == 0 || sub == 0 || uint64(mirror) >= sub {
			return 0, 0, false
		}
		groups := uint64(c.numStripes) / sub
		if groups == 0 {
			return 0, 0, false
		}
		stripeNr := off / sl
		stripeOff := off % sl
		groupIdx := stripeNr % groups
		stripeIdx := groupIdx*sub + uint64(mirror)
		if int(stripeIdx) >= len(c.stripes) {
			return 0, 0, false
		}
		physOff := c.stripes[stripeIdx].offset + (stripeNr/groups)*sl + stripeOff
		avail := sl - stripeOff
		if avail > remain {
			avail = remain
		}
		return physOff, avail, true

	default:
		// Unsupported parity profiles (RAID5/RAID6).
		return 0, 0, false
	}
}

// readLogical reads len(p) bytes starting at Btrfs logical address addr,
// seamlessly handling reads that cross stripe or chunk boundaries.
func (v *volume) readLogical(p []byte, addr uint64) error {
	return v.readLogicalMirror(p, addr, 0)
}

func (v *volume) readLogicalMirror(p []byte, addr uint64, mirror int) error {
	done := 0
	for done < len(p) {
		cur := addr + uint64(done)
		c, ok := findChunk(v.chunks, cur)
		if !ok {
			return fmt.Errorf("btrfs: unmapped logical address %#x", cur)
		}
		phys, avail, ok := mapChunkMirror(c, cur, mirror)
		if !ok {
			return fmt.Errorf("btrfs: cannot map logical address %#x (profile %#x mirror %d)", cur, c.typ&blockGroupProfileMask, mirror)
		}
		want := uint64(len(p) - done)
		if avail < want {
			want = avail
		}
		chunk := p[done : done+int(want)]
		if _, err := v.r.ReadAt(chunk, int64(phys)); err != nil {
			// On mirrored single-device profiles (DUP), fall back to next stripe.
			if mirror == 0 && (c.typ&blockGroupDUP != 0) && len(c.stripes) > 1 {
				if phys2, avail2, ok2 := mapChunkMirror(c, cur, 1); ok2 && avail2 >= want {
					if _, err2 := v.r.ReadAt(chunk, int64(phys2)); err2 == nil {
						done += int(want)
						continue
					}
				}
			}
			return fmt.Errorf("btrfs: read physical %#x (logical %#x): %w", phys, cur, err)
		}
		done += int(want)
	}
	return nil
}

// readNode reads, validates, and caches the B-tree node at logical address bytenr.
// Returned byte slices are immutable and safe to share across goroutines.
func (v *volume) readNode(bytenr uint64) ([]byte, error) {
	v.mu.Lock()
	if blk, ok := v.nodeCache[bytenr]; ok {
		v.mu.Unlock()
		return blk, nil
	}
	v.mu.Unlock()

	buf := make([]byte, v.sb.nodeSize)
	if err := v.readLogical(buf, bytenr); err != nil {
		return nil, err
	}
	if err := v.verifyNode(buf, bytenr); err != nil {
		// If primary mirror fails checksum/header verification, try DUP/RAID1 replica 1.
		if c, ok := findChunk(v.chunks, bytenr); ok && len(c.stripes) > 1 && (c.typ&(blockGroupDUP|blockGroupRAID1|blockGroupRAID10) != 0) {
			alt := make([]byte, v.sb.nodeSize)
			if err2 := v.readLogicalMirror(alt, bytenr, 1); err2 == nil && v.verifyNode(alt, bytenr) == nil {
				buf = alt
			} else {
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	v.mu.Lock()
	if existing, ok := v.nodeCache[bytenr]; ok {
		v.mu.Unlock()
		return existing, nil
	}
	if len(v.nodeCache) >= maxNodeCacheEntries {
		// Evict oldest cached node (FIFO).
		evict := v.nodeOrder[0]
		v.nodeOrder = v.nodeOrder[1:]
		delete(v.nodeCache, evict)
	}
	v.nodeCache[bytenr] = buf
	v.nodeOrder = append(v.nodeOrder, bytenr)
	v.mu.Unlock()
	return buf, nil
}

func (v *volume) verifyNode(buf []byte, expectedBytenr uint64) error {
	if len(buf) < nodeHeaderSize {
		return errors.New("btrfs: short tree node")
	}
	if !verifyChecksum(v.sb.csumType, buf[0:32], buf[32:]) {
		return fmt.Errorf("btrfs: tree node %#x checksum mismatch", expectedBytenr)
	}
	le := binary.LittleEndian
	gotBytenr := le.Uint64(buf[0x30:0x38])
	if gotBytenr != expectedBytenr {
		return fmt.Errorf("btrfs: tree node bytenr mismatch: got %#x, want %#x", gotBytenr, expectedBytenr)
	}
	var hdrFSID [16]byte
	copy(hdrFSID[:], buf[0x20:0x30])
	if hdrFSID != v.sb.fsid {
		if v.sb.incompatFlags&incompatMetadataUUID == 0 || hdrFSID != v.sb.metadataUUID {
			return fmt.Errorf("btrfs: tree node %#x fsid mismatch", expectedBytenr)
		}
	}
	nritems := int(le.Uint32(buf[0x60:0x64]))
	level := buf[0x64]
	if level >= maxBTreeDepth {
		return fmt.Errorf("btrfs: tree node %#x invalid level %d", expectedBytenr, level)
	}
	if level == 0 {
		if nodeHeaderSize+nritems*leafItemSize > len(buf) {
			return fmt.Errorf("btrfs: leaf node %#x nritems %d exceeds nodesize", expectedBytenr, nritems)
		}
	} else {
		if nodeHeaderSize+nritems*keyPtrSize > len(buf) {
			return fmt.Errorf("btrfs: internal node %#x nritems %d exceeds nodesize", expectedBytenr, nritems)
		}
	}
	return nil
}

func leafItem(node []byte, i int) (diskKey, []byte, error) {
	off := nodeHeaderSize + i*leafItemSize
	key := parseDiskKey(node[off : off+diskKeySize])
	le := binary.LittleEndian
	dataOff := int(le.Uint32(node[off+17 : off+21]))
	dataSize := int(le.Uint32(node[off+21 : off+25]))
	start := nodeHeaderSize + dataOff
	end := start + dataSize
	if start < nodeHeaderSize || end < start || end > len(node) {
		return diskKey{}, nil, fmt.Errorf("btrfs: leaf item %d payload out of bounds (%d..%d)", i, start, end)
	}
	return key, node[start:end], nil
}

func internalKeyPtr(node []byte, i int) (diskKey, uint64) {
	off := nodeHeaderSize + i*keyPtrSize
	key := parseDiskKey(node[off : off+diskKeySize])
	blockPtr := binary.LittleEndian.Uint64(node[off+17 : off+25])
	return key, blockPtr
}

// walkItems visits every leaf item in the B-tree rooted at treeRoot whose key
// satisfies minKey <= key <= maxKey in ascending key order.
func (v *volume) walkItems(treeRoot uint64, minKey, maxKey diskKey, fn func(diskKey, []byte) error) error {
	err := v.walkNode(treeRoot, 0, minKey, maxKey, fn)
	if errors.Is(err, errWalkStop) {
		return nil
	}
	return err
}

func (v *volume) walkNode(bytenr uint64, depth int, minKey, maxKey diskKey, fn func(diskKey, []byte) error) error {
	if depth >= maxBTreeDepth {
		return errors.New("btrfs: B-tree depth exceeded")
	}
	node, err := v.readNode(bytenr)
	if err != nil {
		return err
	}
	nritems := int(binary.LittleEndian.Uint32(node[0x60:0x64]))
	level := node[0x64]
	if nritems == 0 {
		return nil
	}
	if level == 0 {
		start := sort.Search(nritems, func(i int) bool {
			k := parseDiskKey(node[nodeHeaderSize+i*leafItemSize:])
			return cmpKey(k, minKey) >= 0
		})
		for i := start; i < nritems; i++ {
			k, data, err := leafItem(node, i)
			if err != nil {
				return err
			}
			if cmpKey(k, maxKey) > 0 {
				return nil
			}
			if err := fn(k, data); err != nil {
				return err
			}
		}
		return nil
	}

	// Internal node: find the rightmost child whose minimum key <= minKey.
	idx := sort.Search(nritems, func(i int) bool {
		k, _ := internalKeyPtr(node, i)
		return cmpKey(k, minKey) > 0
	})
	start := idx - 1
	if start < 0 {
		start = 0
	}
	for i := start; i < nritems; i++ {
		k, childPtr := internalKeyPtr(node, i)
		if cmpKey(k, maxKey) > 0 {
			break
		}
		if err := v.walkNode(childPtr, depth+1, minKey, maxKey, fn); err != nil {
			return err
		}
	}
	return nil
}

// lookupItem finds the exact item with key target in treeRoot.
func (v *volume) lookupItem(treeRoot uint64, target diskKey) ([]byte, bool, error) {
	var found []byte
	var ok bool
	err := v.walkItems(treeRoot, target, target, func(_ diskKey, data []byte) error {
		found = data
		ok = true
		return errWalkStop
	})
	return found, ok, err
}

// findPrevOrEqual finds the item with the largest key <= target in treeRoot.
func (v *volume) findPrevOrEqual(treeRoot uint64, target diskKey) (diskKey, []byte, bool, error) {
	cur := treeRoot
	for depth := 0; depth < maxBTreeDepth; depth++ {
		node, err := v.readNode(cur)
		if err != nil {
			return diskKey{}, nil, false, err
		}
		nritems := int(binary.LittleEndian.Uint32(node[0x60:0x64]))
		level := node[0x64]
		if nritems == 0 {
			return diskKey{}, nil, false, nil
		}
		if level == 0 {
			idx := sort.Search(nritems, func(i int) bool {
				k := parseDiskKey(node[nodeHeaderSize+i*leafItemSize:])
				return cmpKey(k, target) > 0
			})
			if idx == 0 {
				return diskKey{}, nil, false, nil
			}
			k, data, err := leafItem(node, idx-1)
			if err != nil {
				return diskKey{}, nil, false, err
			}
			return k, data, true, nil
		}
		idx := sort.Search(nritems, func(i int) bool {
			k, _ := internalKeyPtr(node, i)
			return cmpKey(k, target) > 0
		})
		if idx == 0 {
			return diskKey{}, nil, false, nil
		}
		_, cur = internalKeyPtr(node, idx-1)
	}
	return diskKey{}, nil, false, errors.New("btrfs: B-tree depth exceeded")
}

// loadChunkTree walks the Chunk Tree (using the bootstrap sys_chunk_array)
// and replaces v.chunks with the complete sorted chunk map.
func (v *volume) loadChunkTree() error {
	var all []chunkEntry
	minKey := diskKey{objectID: FirstChunkTreeOID, typ: KeyTypeChunkItem, offset: 0}
	maxKey := diskKey{objectID: FirstChunkTreeOID, typ: KeyTypeChunkItem, offset: ^uint64(0)}
	err := v.walkItems(v.sb.chunkRoot, minKey, maxKey, func(k diskKey, data []byte) error {
		c, _, err := parseChunkItem(k.offset, data)
		if err != nil {
			return err
		}
		all = append(all, c)
		return nil
	})
	if err != nil {
		return err
	}
	if len(all) > 0 {
		sortChunks(all)
		v.chunks = all
	}
	return nil
}

// rootItem holds parsed fields from a ROOT_ITEM (type 132) in the Root Tree.
type rootItem struct {
	subvolID   uint64
	bytenr     uint64
	rootDirID  uint64
	level      uint8
	generation uint64
}

func parseRootItem(subvolID uint64, data []byte) (rootItem, error) {
	if len(data) < rootItemV0Size {
		return rootItem{}, fmt.Errorf("btrfs: short ROOT_ITEM (%d bytes)", len(data))
	}
	le := binary.LittleEndian
	return rootItem{
		subvolID:   subvolID,
		generation: le.Uint64(data[0xA0:0xA8]),
		rootDirID:  le.Uint64(data[0xA8:0xB0]),
		bytenr:     le.Uint64(data[0xB0:0xB8]),
		level:      data[0xEE],
	}, nil
}

// lookupRootItem looks up the latest ROOT_ITEM for subvolID in the Root Tree.
func (v *volume) lookupRootItem(subvolID uint64) (rootItem, error) {
	v.mu.Lock()
	if ri, ok := v.rootCache[subvolID]; ok {
		v.mu.Unlock()
		return ri, nil
	}
	v.mu.Unlock()

	minKey := diskKey{objectID: subvolID, typ: KeyTypeRootItem, offset: 0}
	maxKey := diskKey{objectID: subvolID, typ: KeyTypeRootItem, offset: ^uint64(0)}
	var latest rootItem
	found := false
	err := v.walkItems(v.sb.root, minKey, maxKey, func(_ diskKey, data []byte) error {
		ri, err := parseRootItem(subvolID, data)
		if err != nil {
			return err
		}
		latest = ri
		found = true
		return nil
	})
	if err != nil {
		return rootItem{}, err
	}
	if !found {
		return rootItem{}, fmt.Errorf("btrfs: subvolume %d: %w", subvolID, fs.ErrNotExist)
	}
	if latest.rootDirID == 0 {
		latest.rootDirID = FirstFreeObjectID
	}

	v.mu.Lock()
	v.rootCache[subvolID] = latest
	v.mu.Unlock()
	return latest, nil
}

// dirEntry is one decoded btrfs_dir_item entry (used by DIR_ITEM and DIR_INDEX).
type dirEntry struct {
	location diskKey
	typ      uint8
	name     string
}

func parseDirEntries(data []byte) ([]dirEntry, error) {
	le := binary.LittleEndian
	var out []dirEntry
	pos := 0
	for pos < len(data) {
		if pos+dirItemHdrSize > len(data) {
			return nil, errors.New("btrfs: truncated dir item header")
		}
		loc := parseDiskKey(data[pos : pos+diskKeySize])
		dataLen := int(le.Uint16(data[pos+25 : pos+27]))
		nameLen := int(le.Uint16(data[pos+27 : pos+29]))
		typ := data[pos+29]
		nameStart := pos + dirItemHdrSize
		entryEnd := nameStart + nameLen + dataLen
		if entryEnd > len(data) {
			return nil, errors.New("btrfs: truncated dir item payload")
		}
		out = append(out, dirEntry{
			location: loc,
			typ:      typ,
			name:     string(data[nameStart : nameStart+nameLen]),
		})
		pos = entryEnd
	}
	return out, nil
}

// lookupDefaultSubvolID checks the Root Tree for the "default" DIR_ITEM under
// sb.rootDirObjectID (typically 6). Falls back to FSTreeObjectID (5).
func (v *volume) lookupDefaultSubvolID() uint64 {
	dirOID := v.sb.rootDirObjectID
	if dirOID == 0 {
		dirOID = RootTreeDirObjectID
	}
	target := diskKey{objectID: dirOID, typ: KeyTypeDirItem, offset: btrfsNameHash("default")}
	data, ok, err := v.lookupItem(v.sb.root, target)
	if err == nil && ok {
		if ents, err := parseDirEntries(data); err == nil {
			for _, e := range ents {
				if e.name == "default" && e.location.typ == KeyTypeRootItem && e.location.objectID != 0 {
					return e.location.objectID
				}
			}
		}
	}
	// Fallback scan of all DIR_ITEM entries under dirOID in case hash differs.
	minKey := diskKey{objectID: dirOID, typ: KeyTypeDirItem, offset: 0}
	maxKey := diskKey{objectID: dirOID, typ: KeyTypeDirItem, offset: ^uint64(0)}
	var subvolID uint64
	_ = v.walkItems(v.sb.root, minKey, maxKey, func(_ diskKey, data []byte) error {
		ents, err := parseDirEntries(data)
		if err != nil {
			return nil
		}
		for _, e := range ents {
			if e.name == "default" && e.location.typ == KeyTypeRootItem && e.location.objectID != 0 {
				subvolID = e.location.objectID
				return errWalkStop
			}
		}
		return nil
	})
	if subvolID != 0 {
		return subvolID
	}
	return FSTreeObjectID
}

// subvolRef records a discovered subvolume name -> subvolume object ID mapping.
type subvolRef struct {
	name     string
	subvolID uint64
}

// discoverSubvolumes enumerates all subvolumes reachable from FSTreeObjectID (5)
// via Root Tree ROOT_REF items (plus DIR_INDEX/DIR_ITEM fallback in tree 5).
func (v *volume) discoverSubvolumes() (map[string]uint64, error) {
	type rawRef struct {
		parentID uint64
		childID  uint64
		dirID    uint64
		name     string
	}
	// Collect all ROOT_REF items in the Root Tree.
	byParent := make(map[uint64][]rawRef)
	minKey := diskKey{objectID: 0, typ: 0, offset: 0}
	maxKey := diskKey{objectID: ^uint64(0), typ: 255, offset: ^uint64(0)}
	err := v.walkItems(v.sb.root, minKey, maxKey, func(k diskKey, data []byte) error {
		if k.typ != KeyTypeRootRef || len(data) < rootRefHdrSize {
			return nil
		}
		le := binary.LittleEndian
		dirID := le.Uint64(data[0:8])
		nameLen := int(le.Uint16(data[16:18]))
		if rootRefHdrSize+nameLen > len(data) {
			return nil
		}
		name := string(data[rootRefHdrSize : rootRefHdrSize+nameLen])
		if name == "" {
			return nil
		}
		byParent[k.objectID] = append(byParent[k.objectID], rawRef{
			parentID: k.objectID,
			childID:  k.offset,
			dirID:    dirID,
			name:     name,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	result := make(map[string]uint64)
	visited := map[uint64]bool{FSTreeObjectID: true}

	// Recursively assemble full relative paths starting from FSTreeObjectID (5).
	var collect func(parentID uint64, prefix string)
	collect = func(parentID uint64, prefix string) {
		parentRoot, err := v.lookupRootItem(parentID)
		if err != nil {
			return
		}
		for _, ref := range byParent[parentID] {
			dirPrefix := v.resolveDirPath(parentRoot, ref.dirID)
			full := joinSubvolPath(prefix, dirPrefix, ref.name)
			if full != "" {
				result[full] = ref.childID
			}
			if !visited[ref.childID] {
				visited[ref.childID] = true
				collect(ref.childID, full)
			}
		}
	}
	collect(FSTreeObjectID, "")

	// Also inspect direct subvolume entries in FS_TREE_OBJECTID's root directory
	// (handles minimal images that link subvolumes via DIR_INDEX/DIR_ITEM without ROOT_REF).
	if fsRoot, err := v.lookupRootItem(FSTreeObjectID); err == nil {
		ents, err := v.readDirEntries(fsRoot.bytenr, fsRoot.rootDirID)
		if err == nil {
			for _, e := range ents {
				if e.location.typ == KeyTypeRootItem && e.name != "" && e.name != "." && e.name != ".." {
					if _, exists := result[e.name]; !exists {
						result[e.name] = e.location.objectID
					}
				}
			}
		}
	}

	return result, nil
}

// resolveDirPath walks INODE_REF items up from dirID to parentRoot.rootDirID to
// produce the relative directory prefix ("" when dirID == parentRoot.rootDirID).
func (v *volume) resolveDirPath(parentRoot rootItem, dirID uint64) string {
	if dirID == 0 || dirID == parentRoot.rootDirID {
		return ""
	}
	var parts []string
	cur := dirID
	for step := 0; step < 64 && cur != parentRoot.rootDirID; step++ {
		minKey := diskKey{objectID: cur, typ: KeyTypeInodeRef, offset: 0}
		maxKey := diskKey{objectID: cur, typ: KeyTypeInodeRef, offset: ^uint64(0)}
		var parentIno uint64
		var name string
		found := false
		_ = v.walkItems(parentRoot.bytenr, minKey, maxKey, func(k diskKey, data []byte) error {
			if len(data) < 10 {
				return nil
			}
			nameLen := int(binary.LittleEndian.Uint16(data[8:10]))
			if 10+nameLen > len(data) {
				return nil
			}
			parentIno = k.offset
			name = string(data[10 : 10+nameLen])
			found = true
			return errWalkStop
		})
		if !found || name == "" || parentIno == cur {
			break
		}
		parts = append(parts, name)
		cur = parentIno
	}
	if len(parts) == 0 {
		return ""
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out += "/" + p
	}
	return out
}

func joinSubvolPath(parts ...string) string {
	out := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if out == "" {
			out = p
		} else {
			out += "/" + p
		}
	}
	return out
}

// readDirEntries reads all directory entries of dirIno in treeRoot, preferring
// DIR_INDEX (one entry per key) and falling back to DIR_ITEM if DIR_INDEX is absent.
func (v *volume) readDirEntries(treeRoot, dirIno uint64) ([]dirEntry, error) {
	var out []dirEntry
	minIdx := diskKey{objectID: dirIno, typ: KeyTypeDirIndex, offset: 0}
	maxIdx := diskKey{objectID: dirIno, typ: KeyTypeDirIndex, offset: ^uint64(0)}
	err := v.walkItems(treeRoot, minIdx, maxIdx, func(_ diskKey, data []byte) error {
		ents, err := parseDirEntries(data)
		if err != nil {
			return err
		}
		out = append(out, ents...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}

	// Fallback to DIR_ITEM when no DIR_INDEX entries are present.
	minItem := diskKey{objectID: dirIno, typ: KeyTypeDirItem, offset: 0}
	maxItem := diskKey{objectID: dirIno, typ: KeyTypeDirItem, offset: ^uint64(0)}
	err = v.walkItems(treeRoot, minItem, maxItem, func(_ diskKey, data []byte) error {
		ents, err := parseDirEntries(data)
		if err != nil {
			return err
		}
		out = append(out, ents...)
		return nil
	})
	return out, err
}

// lookupDirEntry looks up a single child entry by name in O(log N) via DIR_ITEM
// hash key, falling back to DIR_INDEX scan if DIR_ITEM is absent.
func (v *volume) lookupDirEntry(treeRoot, dirIno uint64, name string) (dirEntry, bool, error) {
	target := diskKey{objectID: dirIno, typ: KeyTypeDirItem, offset: btrfsNameHash(name)}
	data, ok, err := v.lookupItem(treeRoot, target)
	if err != nil {
		return dirEntry{}, false, err
	}
	if ok {
		ents, err := parseDirEntries(data)
		if err != nil {
			return dirEntry{}, false, err
		}
		for _, e := range ents {
			if e.name == name {
				return e, true, nil
			}
		}
	}

	// Fallback: check DIR_INDEX (handles images where only DIR_INDEX was written).
	var found dirEntry
	var hit bool
	minIdx := diskKey{objectID: dirIno, typ: KeyTypeDirIndex, offset: 0}
	maxIdx := diskKey{objectID: dirIno, typ: KeyTypeDirIndex, offset: ^uint64(0)}
	err = v.walkItems(treeRoot, minIdx, maxIdx, func(_ diskKey, data []byte) error {
		ents, err := parseDirEntries(data)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if e.name == name {
				found = e
				hit = true
				return errWalkStop
			}
		}
		return nil
	})
	return found, hit, err
}

// inodeNode represents a Btrfs file, directory, or symlink implementing rofs.Node.
type inodeNode struct {
	vol      *volume
	treeID   uint64
	treeRoot uint64
	ino      uint64
	name     string
	size     int64
	mode     uint32
	nlink    uint32
	uid      uint32
	gid      uint32
	modTime  time.Time
}

func (v *volume) lookupInode(treeID, treeRoot, ino uint64, name string) (*inodeNode, error) {
	data, ok, err := v.lookupItem(treeRoot, diskKey{objectID: ino, typ: KeyTypeInodeItem, offset: 0})
	if err != nil {
		return nil, err
	}
	if !ok {
		// Btrfs snapshots represent non-snapshotted nested subvolumes with
		// directory entries pointing to BTRFS_EMPTY_SUBVOL_DIR_OBJECTID (2),
		// which has no on-disk INODE_ITEM.
		if ino == EmptySubvolDirObjectID {
			return &inodeNode{
				vol:      v,
				treeID:   treeID,
				treeRoot: treeRoot,
				ino:      ino,
				name:     name,
				mode:     0x416D, // S_IFDIR | 0555
				nlink:    2,
			}, nil
		}
		return nil, fs.ErrNotExist
	}
	if len(data) < inodeItemSize {
		return nil, fmt.Errorf("btrfs: short inode item %d (%d bytes)", ino, len(data))
	}
	le := binary.LittleEndian
	size := int64(le.Uint64(data[0x10:0x18]))
	nlink := le.Uint32(data[0x28:0x2C])
	uid := le.Uint32(data[0x2C:0x30])
	gid := le.Uint32(data[0x30:0x34])
	mode := le.Uint32(data[0x34:0x38])
	mtimeSec := int64(le.Uint64(data[0x88:0x90]))
	mtimeNsec := int64(le.Uint32(data[0x90:0x94]))
	var modTime time.Time
	if mtimeSec != 0 || mtimeNsec != 0 {
		modTime = time.Unix(mtimeSec, mtimeNsec).UTC()
	}
	if mode&0xF000 == 0x4000 {
		size = 0
	}
	return &inodeNode{
		vol:      v,
		treeID:   treeID,
		treeRoot: treeRoot,
		ino:      ino,
		name:     name,
		size:     size,
		mode:     mode,
		nlink:    nlink,
		uid:      uid,
		gid:      gid,
		modTime:  modTime,
	}, nil
}

// resolveEntry turns a directory entry into an inodeNode, transparently
// descending into child subvolumes when e.location.typ == KeyTypeRootItem.
func (n *inodeNode) resolveEntry(e dirEntry) (*inodeNode, error) {
	switch e.location.typ {
	case KeyTypeInodeItem:
		return n.vol.lookupInode(n.treeID, n.treeRoot, e.location.objectID, e.name)
	case KeyTypeRootItem:
		ri, err := n.vol.lookupRootItem(e.location.objectID)
		if err != nil {
			return nil, err
		}
		return n.vol.lookupInode(ri.subvolID, ri.bytenr, ri.rootDirID, e.name)
	default:
		return nil, fmt.Errorf("btrfs: unsupported dir entry location type %d", e.location.typ)
	}
}

func (n *inodeNode) lookupChild(name string) (*inodeNode, error) {
	if n.mode&0xF000 != 0x4000 {
		return nil, fs.ErrNotExist
	}
	e, ok, err := n.vol.lookupDirEntry(n.treeRoot, n.ino, name)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fs.ErrNotExist
	}
	return n.resolveEntry(e)
}

func (n *inodeNode) Info() (fs.FileInfo, error) { return inodeInfo{n}, nil }

func (n *inodeNode) ReadDir() ([]rofs.Node, error) {
	if n.mode&0xF000 != 0x4000 {
		return nil, errors.New("btrfs: not a directory")
	}
	if n.ino == EmptySubvolDirObjectID {
		return nil, nil
	}
	ents, err := n.vol.readDirEntries(n.treeRoot, n.ino)
	if err != nil {
		return nil, err
	}
	out := make([]rofs.Node, 0, len(ents))
	for _, e := range ents {
		if e.name == "" || e.name == "." || e.name == ".." || e.location.objectID == 0 {
			continue
		}
		child, err := n.resolveEntry(e)
		if err != nil {
			return nil, err
		}
		out = append(out, child)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].(*inodeNode).name < out[j].(*inodeNode).name
	})
	return out, nil
}

func (n *inodeNode) Readlink() (string, error) {
	if n.mode&0xF000 != 0xA000 {
		return "", fs.ErrInvalid
	}
	if n.size == 0 {
		return "", nil
	}
	if n.size > 65536 {
		return "", errors.New("btrfs: symlink target too long")
	}
	buf := make([]byte, n.size)
	got, err := n.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return string(buf[:got]), nil
}

// fileExtent represents a parsed EXTENT_DATA (type 108) item.
type fileExtent struct {
	fileOff      uint64 // key.offset
	ramBytes     uint64
	compression  uint8
	encryption   uint8
	extType      uint8
	inlineData   []byte // when extType == ExtentInline
	diskBytenr   uint64 // when extType == ExtentRegular / ExtentPrealloc
	diskNumBytes uint64
	offset       uint64 // offset into uncompressed extent
	numBytes     uint64 // logical byte length covered in file
}

func parseFileExtent(fileOff uint64, data []byte) (fileExtent, error) {
	if len(data) < extentDataHdrLen {
		return fileExtent{}, errors.New("btrfs: short EXTENT_DATA item")
	}
	le := binary.LittleEndian
	e := fileExtent{
		fileOff:     fileOff,
		ramBytes:    le.Uint64(data[0x08:0x10]),
		compression: data[0x10],
		encryption:  data[0x11],
		extType:     data[0x14],
	}
	if e.encryption != 0 {
		return fileExtent{}, fmt.Errorf("btrfs: unsupported extent encryption %d", e.encryption)
	}
	switch e.extType {
	case ExtentInline:
		e.inlineData = data[extentDataHdrLen:]
		e.numBytes = e.ramBytes
		if e.compression == CompressNone && uint64(len(e.inlineData)) > e.numBytes {
			e.numBytes = uint64(len(e.inlineData))
		}
		return e, nil
	case ExtentRegular, ExtentPrealloc:
		if len(data) < extentDataRegLen {
			return fileExtent{}, errors.New("btrfs: short regular EXTENT_DATA item")
		}
		e.diskBytenr = le.Uint64(data[0x15:0x1D])
		e.diskNumBytes = le.Uint64(data[0x1D:0x25])
		e.offset = le.Uint64(data[0x25:0x2D])
		e.numBytes = le.Uint64(data[0x2D:0x35])
		return e, nil
	default:
		return fileExtent{}, fmt.Errorf("btrfs: unknown extent type %d", e.extType)
	}
}

// findExtentAt locates the extent covering file byte offset pos, or if pos falls
// in a sparse hole, returns (nil, nextExtentStart, nil) where nextExtentStart is
// the start offset of the next extent (^uint64(0) if none).
func (n *inodeNode) findExtentAt(pos uint64) (*fileExtent, uint64, error) {
	target := diskKey{objectID: n.ino, typ: KeyTypeExtentData, offset: pos}
	k, data, ok, err := n.vol.findPrevOrEqual(n.treeRoot, target)
	if err != nil {
		return nil, 0, err
	}
	if ok && k.objectID == n.ino && k.typ == KeyTypeExtentData {
		ext, err := parseFileExtent(k.offset, data)
		if err != nil {
			return nil, 0, err
		}
		if pos >= ext.fileOff && pos < ext.fileOff+ext.numBytes {
			return &ext, 0, nil
		}
	}

	// pos is not covered by the preceding extent: find the next extent after pos.
	nextStart := ^uint64(0)
	if pos < ^uint64(0) {
		minKey := diskKey{objectID: n.ino, typ: KeyTypeExtentData, offset: pos + 1}
		maxKey := diskKey{objectID: n.ino, typ: KeyTypeExtentData, offset: ^uint64(0)}
		err = n.vol.walkItems(n.treeRoot, minKey, maxKey, func(nk diskKey, _ []byte) error {
			nextStart = nk.offset
			return errWalkStop
		})
		if err != nil {
			return nil, 0, err
		}
	}
	return nil, nextStart, nil
}

// readCompressedRegular reads and decompresses a regular compressed extent,
// using the volume's bounded decompressed-extent cache.
func (v *volume) readCompressedRegular(ext *fileExtent) ([]byte, error) {
	ck := extentCacheKey{
		diskBytenr:   ext.diskBytenr,
		diskNumBytes: ext.diskNumBytes,
		compression:  ext.compression,
	}
	v.mu.Lock()
	if cached, ok := v.extCache[ck]; ok {
		v.mu.Unlock()
		return cached, nil
	}
	v.mu.Unlock()

	if ext.diskNumBytes > maxDecompressSize {
		return nil, fmt.Errorf("btrfs: compressed extent disk_num_bytes %d exceeds limit", ext.diskNumBytes)
	}
	raw := make([]byte, ext.diskNumBytes)
	if err := v.readLogical(raw, ext.diskBytenr); err != nil {
		return nil, err
	}
	dec, err := decompressExtent(ext.compression, raw, ext.ramBytes, v.sb.sectorSize)
	if err != nil {
		return nil, err
	}

	v.mu.Lock()
	if existing, ok := v.extCache[ck]; ok {
		v.mu.Unlock()
		return existing, nil
	}
	if len(v.extCache) >= maxExtentCacheEntries {
		evict := v.extOrder[0]
		v.extOrder = v.extOrder[1:]
		delete(v.extCache, evict)
	}
	v.extCache[ck] = dec
	v.extOrder = append(v.extOrder, ck)
	v.mu.Unlock()
	return dec, nil
}

func (n *inodeNode) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	if off >= n.size {
		return 0, io.EOF
	}
	short := false
	if rest := n.size - off; int64(len(p)) > rest {
		p, short = p[:rest], true
	}

	done := 0
	for done < len(p) {
		pos := uint64(off + int64(done))
		ext, nextStart, err := n.findExtentAt(pos)
		if err != nil {
			return done, err
		}
		if ext == nil {
			// Implicit sparse hole until next extent or end of request.
			holeLen := uint64(len(p) - done)
			if nextStart != ^uint64(0) && nextStart > pos && nextStart-pos < holeLen {
				holeLen = nextStart - pos
			}
			clear(p[done : done+int(holeLen)])
			done += int(holeLen)
			continue
		}

		inExt := pos - ext.fileOff
		avail := ext.numBytes - inExt
		chunkLen := uint64(len(p) - done)
		if avail < chunkLen {
			chunkLen = avail
		}
		dst := p[done : done+int(chunkLen)]

		switch ext.extType {
		case ExtentInline:
			var src []byte
			if ext.compression == CompressNone {
				src = ext.inlineData
			} else {
				dec, err := decompressExtent(ext.compression, ext.inlineData, ext.ramBytes, n.vol.sb.sectorSize)
				if err != nil {
					return done, err
				}
				src = dec
			}
			if inExt < uint64(len(src)) {
				copied := copy(dst, src[inExt:])
				if copied < len(dst) {
					clear(dst[copied:])
				}
			} else {
				clear(dst)
			}

		case ExtentPrealloc:
			clear(dst)

		case ExtentRegular:
			if ext.diskBytenr == 0 {
				// Explicit sparse hole extent.
				clear(dst)
			} else if ext.compression == CompressNone {
				if err := n.vol.readLogical(dst, ext.diskBytenr+ext.offset+inExt); err != nil {
					return done, err
				}
			} else {
				dec, err := n.vol.readCompressedRegular(ext)
				if err != nil {
					return done, err
				}
				sliceStart := ext.offset + inExt
				if sliceStart < uint64(len(dec)) {
					copied := copy(dst, dec[sliceStart:])
					if copied < len(dst) {
						clear(dst[copied:])
					}
				} else {
					clear(dst)
				}
			}
		}

		done += int(chunkLen)
	}

	if short {
		return done, io.EOF
	}
	return done, nil
}

type inodeInfo struct{ n *inodeNode }

func (i inodeInfo) Name() string { return i.n.name }
func (i inodeInfo) Size() int64  { return i.n.size }
func (i inodeInfo) Mode() fs.FileMode {
	perm := fs.FileMode(i.n.mode & 0o777)
	if i.n.mode&0o4000 != 0 {
		perm |= fs.ModeSetuid
	}
	if i.n.mode&0o2000 != 0 {
		perm |= fs.ModeSetgid
	}
	if i.n.mode&0o1000 != 0 {
		perm |= fs.ModeSticky
	}
	switch i.n.mode & 0xF000 {
	case 0x4000:
		return fs.ModeDir | perm
	case 0xA000:
		return fs.ModeSymlink | perm
	case 0x8000:
		return perm
	case 0x1000:
		return fs.ModeNamedPipe | perm
	case 0x2000:
		return fs.ModeDevice | fs.ModeCharDevice | perm
	case 0x6000:
		return fs.ModeDevice | perm
	case 0xC000:
		return fs.ModeSocket | perm
	default:
		return fs.ModeIrregular | perm
	}
}
func (i inodeInfo) ModTime() time.Time { return i.n.modTime }
func (i inodeInfo) IsDir() bool        { return i.n.mode&0xF000 == 0x4000 }
func (i inodeInfo) Sys() any           { return nil }
