package anylinuxfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"

	"godeep/fs/apfs"
	"godeep/fs/ext4"
	"godeep/fs/fat"
	"godeep/kernel/block"
)

const (
	btrfsMagicOffset = 0x10040
	btrfsLabelOffset = 0x1012B
	btrfsLabelLen    = 256

	ext4SuperOffset = 1024
	ext4LabelOffset = ext4SuperOffset + 0x78
	ext4LabelLen    = 16
)

var (
	luksMagic  = []byte{'L', 'U', 'K', 'S', 0xba, 0xbe}
	btrfsMagic = []byte("_BHRfS_M")
	gptMagic   = []byte("EFI PART")
)

// GPTPartition describes a partition discovered in a whole-disk GPT image.
type GPTPartition struct {
	Index     int
	Name      string
	Type      string
	UUID      string
	Start     uint64
	Count     uint64
	BlockSize int
}

// ProbeInfo summarizes filesystem or container detection results.
type ProbeInfo struct {
	Type       string
	Label      string
	Version    int
	Encrypted  bool
	Message    string
	Volumes    []apfs.VolumeInfo
	Partitions []GPTPartition
}

// OpenOptions configures opening a filesystem image or block device.
type OpenOptions struct {
	Subvol string
	Offset int64
}

// Opener opens a registered external filesystem (such as btrfs) as an io/fs.FS.
// Offset has already been applied to r by OpenFS before calling an Opener.
type Opener func(r io.ReaderAt, opts OpenOptions) (fs.FS, error)

var (
	openersMu sync.RWMutex
	openers   = map[string]Opener{}
)

// RegisterOpener registers an external filesystem opener by probed type name
// (for example "btrfs").
func RegisterOpener(fsType string, fn Opener) {
	openersMu.Lock()
	defer openersMu.Unlock()
	if fn == nil {
		delete(openers, strings.ToLower(fsType))
		return
	}
	openers[strings.ToLower(fsType)] = fn
}

func getOpener(fsType string) (Opener, bool) {
	openersMu.RLock()
	defer openersMu.RUnlock()
	fn, ok := openers[strings.ToLower(fsType)]
	return fn, ok
}

// Probe inspects superblock magic numbers directly via r without mounting.
func Probe(r io.ReaderAt) ProbeInfo {
	return ProbeWithSize(r, -1)
}

// ProbeWithSize inspects r like Probe, using size (when >= 0) to bound whole-disk
// GPT partition table validation.
func ProbeWithSize(r io.ReaderAt, size int64) ProbeInfo {
	// 1. LUKS / LUKS2 container header at offset 0.
	var luksHdr [8]byte
	if readExact(r, luksHdr[:], 0) && bytes.Equal(luksHdr[:6], luksMagic) {
		ver := int(binary.BigEndian.Uint16(luksHdr[6:8]))
		typ := "luks"
		if ver == 2 {
			typ = "luks2"
		}
		return ProbeInfo{
			Type:      typ,
			Version:   ver,
			Encrypted: true,
			Message:   fmt.Sprintf("LUKS%d encryption detected; unlock the volume before mounting or browsing", ver),
		}
	}

	// 2. Btrfs superblock magic at 0x10040, label at 0x1012B.
	var bm [8]byte
	if readExact(r, bm[:], btrfsMagicOffset) && bytes.Equal(bm[:], btrfsMagic) {
		var lbl [btrfsLabelLen]byte
		readPartial(r, lbl[:], btrfsLabelOffset)
		return ProbeInfo{
			Type:  "btrfs",
			Label: trimCString(lbl[:]),
		}
	}

	// 3. ext2 / ext3 / ext4 superblock magic at 1024 + 0x38.
	if ext4.Probe(r) {
		if f, err := ext4.New(r); err == nil {
			return ProbeInfo{
				Type:  f.Type(),
				Label: f.Label(),
			}
		} else {
			return ProbeInfo{
				Type:    extKindFromSuperblock(r),
				Label:   readExtLabel(r),
				Message: err.Error(),
			}
		}
	}

	// 4. APFS container superblock (NXSB) with Fletcher-64 validation.
	if label, ok := apfs.Identify(r); ok {
		info := ProbeInfo{
			Type:      "apfs",
			Label:     label,
			Encrypted: strings.Contains(strings.ToLower(label), "encrypted"),
		}
		if vols, err := apfs.Volumes(r); err == nil {
			info.Volumes = vols
		}
		return info
	}

	// 5. Whole-disk GPT header at LBA 1 (512-byte or 4096-byte logical sectors).
	if info, ok := probeGPT(r, size); ok {
		return info
	}

	// 6. FAT12 / FAT16 / FAT32 boot sector.
	if f, err := fat.New(r); err == nil {
		return ProbeInfo{
			Type:  strings.ToLower(f.Type()),
			Label: f.Label(),
		}
	}

	return ProbeInfo{Type: "unknown"}
}

// OpenFS probes r (after applying opts.Offset when > 0) and opens the
// filesystem using a registered external opener or built-in ext4/fat/apfs reader.
func OpenFS(r io.ReaderAt, opts OpenOptions) (fs.FS, ProbeInfo, error) {
	sub, err := newOffsetReaderAt(r, opts.Offset)
	if err != nil {
		return nil, ProbeInfo{}, err
	}
	info := Probe(sub)

	if fn, ok := getOpener(info.Type); ok {
		childOpts := opts
		childOpts.Offset = 0
		fsys, err := fn(sub, childOpts)
		if err != nil {
			return nil, info, err
		}
		return fsys, info, nil
	}

	switch info.Type {
	case "ext2", "ext3", "ext4":
		f, err := ext4.New(sub)
		if err != nil {
			return nil, info, err
		}
		return f, info, nil
	case "fat12", "fat16", "fat32":
		f, err := fat.New(sub)
		if err != nil {
			return nil, info, err
		}
		return f, info, nil
	case "apfs":
		if opts.Subvol != "" {
			vols, err := apfs.Volumes(sub)
			if err != nil {
				return nil, info, err
			}
			for _, v := range vols {
				if v.Name == opts.Subvol {
					f, err := apfs.OpenVolume(sub, v.Index)
					if err != nil {
						return nil, info, err
					}
					return f, info, nil
				}
			}
			return nil, info, fmt.Errorf("anylinuxfs: APFS volume %q not found", opts.Subvol)
		}
		f, err := apfs.Open(sub)
		if err != nil {
			return nil, info, err
		}
		return f, info, nil
	case "luks", "luks2":
		return nil, info, errors.New(info.Message)
	case "gpt":
		return nil, info, errors.New("anylinuxfs: target is a GPT whole-disk image; pass --offset BYTES for a specific partition")
	case "btrfs":
		return nil, info, errors.New("anylinuxfs: btrfs support is not registered in this build")
	default:
		return nil, info, fmt.Errorf("anylinuxfs: unsupported or unrecognized filesystem (%s)", info.Type)
	}
}

type readerBlockDevice struct {
	r      io.ReaderAt
	bs     int
	blocks uint64
}

func (d readerBlockDevice) BlockSize() int { return d.bs }
func (d readerBlockDevice) Blocks() uint64 { return d.blocks }
func (d readerBlockDevice) ReadBlocks(_ context.Context, lba uint64, p []byte) error {
	if err := block.Check(d, lba, p); err != nil {
		return err
	}
	n, err := d.r.ReadAt(p, int64(lba)*int64(d.bs))
	if err != nil && (!errors.Is(err, io.EOF) || n < len(p)) {
		return err
	}
	return nil
}

func probeGPT(r io.ReaderAt, size int64) (ProbeInfo, bool) {
	for _, bs := range []int{512, 4096} {
		hdr := make([]byte, 92)
		if !readExact(r, hdr, int64(bs)) || !bytes.Equal(hdr[:8], gptMagic) {
			continue
		}
		var blocks uint64
		if size >= 0 {
			blocks = uint64(size) / uint64(bs)
		} else {
			altLBA := binary.LittleEndian.Uint64(hdr[32:40])
			lastUsable := binary.LittleEndian.Uint64(hdr[48:56])
			if altLBA > 0 {
				blocks = altLBA + 1
			} else if lastUsable > 0 {
				blocks = lastUsable + 1
			}
		}
		if blocks < 2 {
			continue
		}
		dev := readerBlockDevice{r: r, bs: bs, blocks: blocks}
		parts, scheme, err := block.Partitions(context.Background(), dev)
		if err != nil {
			return ProbeInfo{
				Type:    "gpt",
				Message: err.Error(),
			}, true
		}
		info := ProbeInfo{
			Type:       scheme,
			Partitions: make([]GPTPartition, 0, len(parts)),
		}
		for _, p := range parts {
			info.Partitions = append(info.Partitions, GPTPartition{
				Index:     p.Index,
				Name:      p.Name,
				Type:      p.Type,
				UUID:      p.UUID,
				Start:     p.Start,
				Count:     p.Count,
				BlockSize: bs,
			})
		}
		return info, true
	}
	return ProbeInfo{}, false
}

func readExact(r io.ReaderAt, dst []byte, off int64) bool {
	n, err := r.ReadAt(dst, off)
	return n == len(dst) && (err == nil || errors.Is(err, io.EOF))
}

func readPartial(r io.ReaderAt, dst []byte, off int64) int {
	n, _ := r.ReadAt(dst, off)
	return n
}

func readExtLabel(r io.ReaderAt) string {
	var lbl [ext4LabelLen]byte
	n := readPartial(r, lbl[:], ext4LabelOffset)
	return trimCString(lbl[:n])
}

func extKindFromSuperblock(r io.ReaderAt) string {
	var compatBuf [8]byte
	if !readExact(r, compatBuf[:], ext4SuperOffset+0x5c) {
		return "ext4"
	}
	compat := binary.LittleEndian.Uint32(compatBuf[0:4])
	incompat := binary.LittleEndian.Uint32(compatBuf[4:8])
	switch {
	case incompat&(0x40|0x80|0x200) != 0:
		return "ext4"
	case compat&0x4 != 0:
		return "ext3"
	default:
		return "ext2"
	}
}

func trimCString(b []byte) string {
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	return strings.TrimRight(string(b), "\x00")
}
