// Package nvram implements Apple Silicon NVRAM v3 parsing and updating
// (IONVRAMV3Handler.cpp / Asahi apple-nvram) plus a fenced SPI NOR flash
// reader/writer for the NVRAM partition, enabling GoBoot to set
// system:alt-boot-volume and reboot directly into macOS without user input.
package nvram

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
)

const (
	// PartitionSize is the size of one Apple NVRAM v3 bank (64 KiB).
	PartitionSize = 0x10000

	storeSignature  = "3VVN"
	storeVersion    = 0x01
	storeHeaderSize = 24

	varDataMagic         = 0x55AA
	varHeaderSize        = 36
	varAdded             = 0x7F
	varInDeletedTrans    = 0xFE
	varDeleted           = 0xFD
	varInvalidatedMask   = varDeleted & varInDeletedTrans
	apfsGPTTypeRawBE     = "EF57347C-0000-AA11-AA11-00306543ECAC"
	AltBootVolumeKey     = "alt-boot-volume"
	DefaultNVRAMOffset   = 0x700000
	DefaultNVRAMSize     = 0x100000
	DefaultSectorSize    = 0x1000
)

var (
	// AppleCommonGUID is the NVRAM v3 GUID for common variables.
	AppleCommonGUID = [16]byte{
		0x7C, 0x43, 0x61, 0x10, 0xAB, 0x2A, 0x4B, 0xBB,
		0xA8, 0x80, 0xFE, 0x41, 0x99, 0x5C, 0x9F, 0x82,
	}
	// AppleSystemGUID is the NVRAM v3 GUID for system variables (boot-volume, alt-boot-volume).
	AppleSystemGUID = [16]byte{
		0x40, 0xA0, 0xDD, 0xD2, 0x77, 0xF8, 0x43, 0x92,
		0xB4, 0xA3, 0x1E, 0x73, 0x04, 0x20, 0x65, 0x16,
	}
)

// VarType selects the Apple NVRAM v3 variable namespace.
type VarType int

const (
	VarCommon VarType = iota
	VarSystem
)

type storeHeader struct {
	size       uint32
	generation uint32
	state      byte
	flags      byte
	version    byte
	reserved   byte
	systemSize uint32
	commonSize uint32
}

type varEntry struct {
	state byte
	attrs uint32
	guid  [16]byte
	crc   uint32
	key   []byte
	value []byte
}

func (v *varEntry) typ() VarType {
	if v.guid == AppleSystemGUID {
		return VarSystem
	}
	return VarCommon
}

func (v *varEntry) size() int {
	return varHeaderSize + len(v.key) + 1 + len(v.value)
}

func (v *varEntry) serialize(dst []byte) []byte {
	var hdr [varHeaderSize]byte
	binary.LittleEndian.PutUint16(hdr[0:2], varDataMagic)
	hdr[2] = v.state
	hdr[3] = 0
	binary.LittleEndian.PutUint32(hdr[4:8], v.attrs)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(v.key)+1))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(v.value)))
	copy(hdr[16:32], v.guid[:])
	binary.LittleEndian.PutUint32(hdr[32:36], v.crc)
	dst = append(dst, hdr[:]...)
	dst = append(dst, v.key...)
	dst = append(dst, 0)
	dst = append(dst, v.value...)
	return dst
}

type bankKind int

const (
	bankEmpty bankKind = iota
	bankInvalid
	bankValid
)

type bank struct {
	kind           bankKind
	header         storeHeader
	entries        []varEntry
	emptyRegionEnd int
}

func (b *bank) totalUsed() int {
	n := storeHeaderSize
	for i := range b.entries {
		n += b.entries[i].size()
	}
	return n
}

func (b *bank) usedByType(t VarType) int {
	n := 0
	for i := range b.entries {
		if b.entries[i].state == varAdded && b.entries[i].typ() == t {
			n += b.entries[i].size()
		}
	}
	return n
}

func (b *bank) serialize() []byte {
	sz := int(b.header.size)
	out := make([]byte, 0, sz)
	var hdr [storeHeaderSize]byte
	copy(hdr[0:4], storeSignature)
	binary.LittleEndian.PutUint32(hdr[4:8], b.header.size)
	binary.LittleEndian.PutUint32(hdr[8:12], b.header.generation)
	hdr[12] = b.header.state
	hdr[13] = b.header.flags
	hdr[14] = b.header.version
	hdr[15] = 0
	binary.LittleEndian.PutUint32(hdr[16:20], b.header.systemSize)
	binary.LittleEndian.PutUint32(hdr[20:24], b.header.commonSize)
	out = append(out, hdr[:]...)
	for i := range b.entries {
		out = b.entries[i].serialize(out)
	}
	for len(out) < sz {
		out = append(out, 0xFF)
	}
	return out
}

func (b *bank) cloneActive() bank {
	next := bank{
		kind:           bankValid,
		header:         b.header,
		emptyRegionEnd: int(b.header.size),
	}
	next.header.generation++
	for _, e := range b.entries {
		if e.state == varAdded {
			cp := e
			cp.key = append([]byte(nil), e.key...)
			cp.value = append([]byte(nil), e.value...)
			next.entries = append(next.entries, cp)
		}
	}
	return next
}

// Store is a parsed Apple NVRAM v3 multi-bank region.
type Store struct {
	banks  []bank
	active int
}

// Parse parses a raw Apple NVRAM v3 partition image (a multiple of 64 KiB).
func Parse(raw []byte) (*Store, error) {
	if len(raw) < PartitionSize {
		return nil, fmt.Errorf("nvram: image too small (%d bytes)", len(raw))
	}
	count := len(raw) / PartitionSize
	banks := make([]bank, count)
	active := -1
	var maxGen uint32
	for i := 0; i < count; i++ {
		off := i * PartitionSize
		b := parseBank(raw[off : off+PartitionSize])
		banks[i] = b
		if b.kind == bankValid && (active < 0 || b.header.generation > maxGen) {
			active = i
			maxGen = b.header.generation
		}
	}
	if active < 0 {
		return nil, errors.New("nvram: no valid v3 bank found")
	}
	return &Store{banks: banks, active: active}, nil
}

func parseBank(data []byte) bank {
	if len(data) < storeHeaderSize || string(data[0:4]) != storeSignature || data[14] != storeVersion {
		for _, c := range data {
			if c != 0xFF {
				return bank{kind: bankInvalid}
			}
		}
		return bank{kind: bankEmpty}
	}
	hdr := storeHeader{
		size:       binary.LittleEndian.Uint32(data[4:8]),
		generation: binary.LittleEndian.Uint32(data[8:12]),
		state:      data[12],
		flags:      data[13],
		version:    data[14],
		reserved:   data[15],
		systemSize: binary.LittleEndian.Uint32(data[16:20]),
		commonSize: binary.LittleEndian.Uint32(data[20:24]),
	}
	if hdr.size < storeHeaderSize || int(hdr.size) > len(data) {
		return bank{kind: bankInvalid}
	}
	sz := int(hdr.size)
	off := storeHeaderSize
	emptyEnd := sz
	var entries []varEntry

	for off+varHeaderSize < sz {
		allEmpty := true
		for i := 0; i < varHeaderSize; i++ {
			if data[off+i] != 0 && data[off+i] != 0xFF {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			off += varHeaderSize
			for off < sz {
				if data[off] != 0xFF {
					emptyEnd = off
					break
				}
				off++
			}
			break
		}
		if binary.LittleEndian.Uint16(data[off:off+2]) != varDataMagic {
			emptyEnd = off
			break
		}
		state := data[off+2]
		attrs := binary.LittleEndian.Uint32(data[off+4 : off+8])
		nameSize := int(binary.LittleEndian.Uint32(data[off+8 : off+12]))
		dataSize := int(binary.LittleEndian.Uint32(data[off+12 : off+16]))
		var guid [16]byte
		copy(guid[:], data[off+16:off+32])
		crc := binary.LittleEndian.Uint32(data[off+32 : off+36])

		if nameSize < 1 || dataSize < 0 || off+varHeaderSize+nameSize+dataSize > sz {
			emptyEnd = off
			break
		}
		kBegin := off + varHeaderSize
		kEnd := kBegin + nameSize
		vBegin := kEnd
		vEnd := vBegin + dataSize
		val := data[vBegin:vEnd]
		if crc32.ChecksumIEEE(val) != crc {
			return bank{kind: bankInvalid}
		}
		entries = append(entries, varEntry{
			state: state,
			attrs: attrs,
			guid:  guid,
			crc:   crc,
			key:   append([]byte(nil), data[kBegin:kEnd-1]...),
			value: append([]byte(nil), val...),
		})
		off = vEnd
	}
	return bank{
		kind:           bankValid,
		header:         hdr,
		entries:        entries,
		emptyRegionEnd: emptyEnd,
	}
}

// ActiveBank returns the index and generation of the currently active bank.
func (s *Store) ActiveBank() (index int, generation uint32) {
	return s.active, s.banks[s.active].header.generation
}

// Get returns the active value of key in the given namespace, if present.
func (s *Store) Get(key string, typ VarType) ([]byte, bool) {
	kb := []byte(key)
	b := &s.banks[s.active]
	for i := range b.entries {
		e := &b.entries[i]
		if e.state == varAdded && e.typ() == typ && bytes.Equal(e.key, kb) {
			return append([]byte(nil), e.value...), true
		}
	}
	return nil, false
}

// Set invalidates any previous active instance of key in typ and appends the new value.
func (s *Store) Set(key string, value []byte, typ VarType) {
	kb := []byte(key)
	b := &s.banks[s.active]
	for i := range b.entries {
		e := &b.entries[i]
		if e.state == varAdded && e.typ() == typ && bytes.Equal(e.key, kb) {
			e.state = e.state & varInvalidatedMask
		}
	}
	guid := AppleCommonGUID
	if typ == VarSystem {
		guid = AppleSystemGUID
	}
	b.entries = append(b.entries, varEntry{
		state: varAdded,
		attrs: 0,
		guid:  guid,
		crc:   crc32.ChecksumIEEE(value),
		key:   append([]byte(nil), kb...),
		value: append([]byte(nil), value...),
	})
}

// WritePlan describes the exact flash operation to commit pending changes.
type WritePlan struct {
	Offset    uint32 // byte offset within the NVRAM partition (multiple of PartitionSize)
	NeedErase bool   // true if the target 64 KiB bank must be erased before programming
	Data      []byte // full 64 KiB bank image to program
}

// PlanWrite validates size limits and returns the flash WritePlan.
// When the active bank has room, NeedErase is false (append-only 1->0 write).
// When full, it rolls over to the next bank with generation+1.
func (s *Store) PlanWrite() (WritePlan, error) {
	ap := &s.banks[s.active]
	if ap.usedByType(VarSystem) > int(ap.header.systemSize) {
		return WritePlan{}, errors.New("nvram: system section full")
	}
	if ap.usedByType(VarCommon) > int(ap.header.commonSize) {
		return WritePlan{}, errors.New("nvram: common section full")
	}
	if ap.totalUsed() <= ap.emptyRegionEnd {
		return WritePlan{
			Offset:    uint32(s.active * PartitionSize),
			NeedErase: false,
			Data:      ap.serialize(),
		}, nil
	}
	nextIdx := (s.active + 1) % len(s.banks)
	needErase := s.banks[nextIdx].kind != bankEmpty
	nextBank := ap.cloneActive()
	if nextBank.totalUsed() > int(nextBank.header.size) {
		return WritePlan{}, errors.New("nvram: bank full even after compaction")
	}
	s.banks[nextIdx] = nextBank
	s.active = nextIdx
	return WritePlan{
		Offset:    uint32(nextIdx * PartitionSize),
		NeedErase: needErase,
		Data:      nextBank.serialize(),
	}, nil
}

// SwapGPTGUID converts a standard GPT GUID string ("XXXXXXXX-XXXX-XXXX-XXXX-XXXXXXXXXXXX",
// where the first 3 fields were decoded little-endian from disk) into Apple NVRAM's
// raw big-endian byte-order UUID string (matching asahi-bless swap_uuid).
func SwapGPTGUID(gptGUID string) (string, error) {
	var a uint32
	var b, c uint16
	var d [8]byte
	s := strings.ToUpper(strings.TrimSpace(gptGUID))
	if _, err := fmt.Sscanf(s, "%08X-%04X-%04X-%02X%02X-%02X%02X%02X%02X%02X%02X",
		&a, &b, &c, &d[0], &d[1], &d[2], &d[3], &d[4], &d[5], &d[6], &d[7]); err != nil {
		return "", fmt.Errorf("nvram: bad GUID %q: %w", gptGUID, err)
	}
	var raw [16]byte
	binary.LittleEndian.PutUint32(raw[0:4], a)
	binary.LittleEndian.PutUint16(raw[4:6], b)
	binary.LittleEndian.PutUint16(raw[6:8], c)
	copy(raw[8:16], d[:])
	return fmt.Sprintf("%02X%02X%02X%02X-%02X%02X-%02X%02X-%02X%02X-%02X%02X%02X%02X%02X%02X",
		raw[0], raw[1], raw[2], raw[3], raw[4], raw[5], raw[6], raw[7],
		raw[8], raw[9], raw[10], raw[11], raw[12], raw[13], raw[14], raw[15]), nil
}

// FormatBootVolume builds the Apple Silicon NVRAM boot-volume / alt-boot-volume
// string from a GPT APFS partition UUID (as reported by kernel/block.Partition.UUID)
// and an APFS volume group UUID (as reported by fs/apfs.VolumeInfo.VolumeGroupUUID).
func FormatBootVolume(gptPartUUID, apfsVolGroupUUID string) (string, error) {
	partRaw, err := SwapGPTGUID(gptPartUUID)
	if err != nil {
		return "", err
	}
	vg := strings.ToUpper(strings.TrimSpace(apfsVolGroupUUID))
	if len(vg) != 36 {
		return "", fmt.Errorf("nvram: bad APFS volume group UUID %q", apfsVolGroupUUID)
	}
	return apfsGPTTypeRawBE + ":" + partRaw + ":" + vg, nil
}
