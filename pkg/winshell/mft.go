package winshell

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
)

// NTFSBootSector holds key geometry decoded from an NTFS volume's sector 0 (BPB).
type NTFSBootSector struct {
	BytesPerSector    uint16
	SectorsPerCluster uint8
	ClusterSize       uint32
	MFTStartLCN       uint64
	MFTStartOffset    uint64
	MFTRecordSize     uint32
}

// ParseNTFSBootSector decodes an NTFS 512-byte boot sector (BPB).
func ParseNTFSBootSector(sec []byte) (NTFSBootSector, error) {
	if len(sec) < 84 {
		return NTFSBootSector{}, errors.New("ntfs: boot sector too short")
	}
	if string(sec[3:11]) != "NTFS    " {
		return NTFSBootSector{}, errors.New("ntfs: missing NTFS OEM signature")
	}
	bps := binary.LittleEndian.Uint16(sec[11:13])
	spc := sec[13]
	if bps == 0 || spc == 0 {
		return NTFSBootSector{}, errors.New("ntfs: invalid sector/cluster size")
	}
	clusterSize := uint32(bps) * uint32(spc)
	mftLCN := binary.LittleEndian.Uint64(sec[48:56])
	rawRec := int8(sec[64])
	var recSize uint32
	if rawRec < 0 {
		recSize = 1 << uint(-rawRec)
	} else {
		recSize = uint32(rawRec) * clusterSize
	}
	if recSize < 512 || recSize > 65536 {
		return NTFSBootSector{}, errors.New("ntfs: implausible MFT record size")
	}
	return NTFSBootSector{
		BytesPerSector:    bps,
		SectorsPerCluster: spc,
		ClusterSize:       clusterSize,
		MFTStartLCN:       mftLCN,
		MFTStartOffset:    mftLCN * uint64(clusterSize),
		MFTRecordSize:     recSize,
	}, nil
}

// MFTRecord is the parsed summary of a single NTFS FILE record.
type MFTRecord struct {
	RecordNum uint64
	ParentRef uint64
	Name      string
	Size      int64
	IsDir     bool
	InUse     bool
}

const (
	mftAttrFileName = 0x30
	mftAttrData     = 0x80
	mftAttrEnd      = 0xFFFFFFFF
)

// ParseMFTRecord parses a single NTFS "FILE" record (typically 1024 bytes),
// applying the Update Sequence Array (USA) fixup in place on a copy and
// extracting the preferred Win32/POSIX filename and unnamed $DATA size.
func ParseMFTRecord(raw []byte, recordNum uint64) (MFTRecord, bool) {
	if len(raw) < 48 || string(raw[0:4]) != "FILE" {
		return MFTRecord{}, false
	}
	flags := binary.LittleEndian.Uint16(raw[22:24])
	inUse := (flags & 0x0001) != 0
	isDir := (flags & 0x0002) != 0
	if !inUse {
		return MFTRecord{RecordNum: recordNum, InUse: false}, false
	}

	// Copy before applying USA fixups so caller's buffer stays immutable.
	buf := make([]byte, len(raw))
	copy(buf, raw)
	usaOff := int(binary.LittleEndian.Uint16(buf[4:6]))
	usaCount := int(binary.LittleEndian.Uint16(buf[6:8]))
	if usaOff >= 42 && usaCount >= 2 && usaOff+usaCount*2 <= len(buf) {
		usn := binary.LittleEndian.Uint16(buf[usaOff : usaOff+2])
		for i := 1; i < usaCount; i++ {
			secEnd := i*512 - 2
			if secEnd+2 > len(buf) {
				break
			}
			if binary.LittleEndian.Uint16(buf[secEnd:secEnd+2]) == usn {
				buf[secEnd] = buf[usaOff+i*2]
				buf[secEnd+1] = buf[usaOff+i*2+1]
			}
		}
	}

	attrOff := int(binary.LittleEndian.Uint16(buf[20:22]))
	rec := MFTRecord{
		RecordNum: recordNum,
		InUse:     true,
		IsDir:     isDir,
	}
	bestNamespace := byte(0xFF) // prefer POSIX(0) / Win32(1) / Win32+DOS(3) over DOS(2)

	for attrOff+16 <= len(buf) {
		attrType := binary.LittleEndian.Uint32(buf[attrOff : attrOff+4])
		if attrType == mftAttrEnd || attrType == 0 {
			break
		}
		attrLen := int(binary.LittleEndian.Uint32(buf[attrOff+4 : attrOff+8]))
		if attrLen < 16 || attrOff+attrLen > len(buf) {
			break
		}
		nonResident := buf[attrOff+8]
		nameLen := buf[attrOff+9]

		switch attrType {
		case mftAttrFileName:
			if nonResident == 0 && attrOff+24 <= len(buf) {
				valLen := int(binary.LittleEndian.Uint32(buf[attrOff+16 : attrOff+20]))
				valOff := int(binary.LittleEndian.Uint16(buf[attrOff+20 : attrOff+22]))
				p := attrOff + valOff
				if valLen >= 66 && p+valLen <= attrOff+attrLen {
					parentRef := binary.LittleEndian.Uint64(buf[p:p+8]) & 0x0000FFFFFFFFFFFF
					fnLen := int(buf[p+64])
					ns := buf[p+65]
					if p+66+fnLen*2 <= attrOff+attrLen {
						u16 := make([]uint16, fnLen)
						for k := 0; k < fnLen; k++ {
							u16[k] = binary.LittleEndian.Uint16(buf[p+66+k*2 : p+66+k*2+2])
						}
						name := string(utf16.Decode(u16))
						// Prefer Win32/POSIX names over 8.3 DOS short names (namespace 2).
						if bestNamespace == 0xFF || (bestNamespace == 2 && ns != 2) {
							rec.Name = name
							rec.ParentRef = parentRef
							bestNamespace = ns
						}
					}
				}
			}
		case mftAttrData:
			// Unnamed primary data stream only (nameLen == 0).
			if nameLen == 0 {
				if nonResident == 0 && attrOff+20 <= len(buf) {
					rec.Size = int64(binary.LittleEndian.Uint32(buf[attrOff+16 : attrOff+20]))
				} else if nonResident == 1 && attrOff+56 <= len(buf) {
					rec.Size = int64(binary.LittleEndian.Uint64(buf[attrOff+48 : attrOff+56]))
				}
			}
		}
		attrOff += attrLen
	}
	if rec.Name == "" {
		return MFTRecord{}, false
	}
	return rec, true
}

// ReconstructMFTPaths resolves parent record links into full drive paths
// (e.g. `C:\Users\...`), skipping excluded directory names and NTFS metadata ($*).
func ReconstructMFTPaths(driveRoot string, records map[uint64]MFTRecord, exclude []string) []FileEntry {
	excl := make(map[string]bool, len(exclude))
	for _, e := range exclude {
		if t := strings.ToLower(strings.TrimSpace(e)); t != "" {
			excl[t] = true
		}
	}
	root := strings.TrimRight(driveRoot, `\/`)
	if root == "" {
		root = "C:"
	}

	pathCache := make(map[uint64]string, len(records))
	pathCache[5] = root // NTFS record 5 is always the volume root directory.

	var resolve func(id uint64, depth int) (string, bool)
	resolve = func(id uint64, depth int) (string, bool) {
		if p, ok := pathCache[id]; ok {
			return p, p != ""
		}
		if depth > 64 {
			return "", false
		}
		rec, ok := records[id]
		if !ok || strings.HasPrefix(rec.Name, "$") || excl[strings.ToLower(rec.Name)] {
			pathCache[id] = ""
			return "", false
		}
		if rec.ParentRef == id || rec.ParentRef == 5 {
			p := root + `\` + rec.Name
			pathCache[id] = p
			return p, true
		}
		parentPath, ok := resolve(rec.ParentRef, depth+1)
		if !ok || parentPath == "" {
			pathCache[id] = ""
			return "", false
		}
		p := parentPath + `\` + rec.Name
		pathCache[id] = p
		return p, true
	}

	out := make([]FileEntry, 0, len(records))
	for id, rec := range records {
		if id < 16 || strings.HasPrefix(rec.Name, "$") {
			continue
		}
		full, ok := resolve(id, 0)
		if !ok {
			continue
		}
		dir := filepath.Dir(full)
		out = append(out, FileEntry{
			Path:      full,
			Name:      rec.Name,
			Dir:       dir,
			Ext:       strings.ToLower(filepath.Ext(rec.Name)),
			Size:      rec.Size,
			IsDir:     rec.IsDir,
			RecordNum: id,
		})
	}
	return out
}

// AggregateDiskUsage computes top directories and top files from a flat list of
// FileEntries (works identically whether fed by NTFS $MFT or directory walk).
func AggregateDiskUsage(root, method string, entries []FileEntry, topN int) DiskReport {
	if topN <= 0 {
		topN = 25
	}
	dirSizes := make(map[string]int64)
	dirFiles := make(map[string]int64)
	var totalBytes, totalFiles int64
	var files []FileEntry

	normRoot := strings.TrimRight(strings.ReplaceAll(root, "/", `\`), `\`)
	for _, e := range entries {
		if e.IsDir || e.Size < 0 {
			continue
		}
		totalBytes += e.Size
		totalFiles++
		files = append(files, e)

		// Roll up bytes into every ancestor directory up to root.
		cur := strings.TrimRight(strings.ReplaceAll(e.Dir, "/", `\`), `\`)
		for cur != "" {
			dirSizes[cur] += e.Size
			dirFiles[cur]++
			if strings.EqualFold(cur, normRoot) {
				break
			}
			idx := strings.LastIndexByte(cur, '\\')
			if idx <= 0 {
				break
			}
			cur = cur[:idx]
		}
	}

	pct := func(b int64) float64 {
		if totalBytes <= 0 {
			return 0
		}
		return float64(b) * 100.0 / float64(totalBytes)
	}

	topDirs := make([]DiskEntry, 0, len(dirSizes))
	for p, sz := range dirSizes {
		if strings.EqualFold(p, normRoot) {
			continue
		}
		name := p
		if idx := strings.LastIndexByte(p, '\\'); idx >= 0 && idx+1 < len(p) {
			name = p[idx+1:]
		}
		topDirs = append(topDirs, DiskEntry{
			Path:    p,
			Name:    name,
			Bytes:   sz,
			Files:   dirFiles[p],
			Percent: pct(sz),
			IsDir:   true,
		})
	}
	sort.Slice(topDirs, func(i, j int) bool {
		if topDirs[i].Bytes != topDirs[j].Bytes {
			return topDirs[i].Bytes > topDirs[j].Bytes
		}
		return topDirs[i].Path < topDirs[j].Path
	})
	if len(topDirs) > topN {
		topDirs = topDirs[:topN]
	}

	sort.Slice(files, func(i, j int) bool {
		if files[i].Size != files[j].Size {
			return files[i].Size > files[j].Size
		}
		return files[i].Path < files[j].Path
	})
	if len(files) > topN {
		files = files[:topN]
	}
	topFiles := make([]DiskEntry, len(files))
	for i, f := range files {
		topFiles[i] = DiskEntry{
			Path:    f.Path,
			Name:    f.Name,
			Bytes:   f.Size,
			Files:   1,
			Percent: pct(f.Size),
			IsDir:   false,
		}
	}

	return DiskReport{
		Root:       root,
		Method:     method,
		TotalBytes: totalBytes,
		TotalFiles: totalFiles,
		TopDirs:    topDirs,
		TopFiles:   topFiles,
	}
}

// ParseRecycleBinMeta parses a Windows Vista/10/11 `$Recycle.Bin\$I*` binary
// metadata header (versions 1 and 2) to extract size, deletion timestamp, and
// original UTF-16LE file path.
func ParseRecycleBinMeta(raw []byte, metaFile string) (RecycleItem, bool) {
	if len(raw) < 28 {
		return RecycleItem{}, false
	}
	ver := binary.LittleEndian.Uint64(raw[0:8])
	size := int64(binary.LittleEndian.Uint64(raw[8:16]))
	ft := int64(binary.LittleEndian.Uint64(raw[16:24]))

	var nameBytes []byte
	switch ver {
	case 1:
		nameBytes = raw[24:]
	case 2:
		if len(raw) < 32 {
			return RecycleItem{}, false
		}
		chars := int(binary.LittleEndian.Uint32(raw[24:28]))
		if chars <= 0 || 28+chars*2 > len(raw) {
			nameBytes = raw[28:]
		} else {
			nameBytes = raw[28 : 28+chars*2]
		}
	default:
		return RecycleItem{}, false
	}
	u16 := make([]uint16, 0, len(nameBytes)/2)
	for i := 0; i+1 < len(nameBytes); i += 2 {
		v := binary.LittleEndian.Uint16(nameBytes[i : i+2])
		if v == 0 {
			break
		}
		u16 = append(u16, v)
	}
	orig := string(utf16.Decode(u16))
	if orig == "" {
		return RecycleItem{}, false
	}
	return RecycleItem{
		OriginalPath: orig,
		MetaFile:     metaFile,
		SizeBytes:    size,
		DeletedAt:    formatWindowsFileTime(ft),
	}, true
}

func formatWindowsFileTime(ft int64) string {
	const epochDiff = 116444736000000000
	if ft <= epochDiff {
		return ""
	}
	sec := (ft - epochDiff) / 10000000
	return unixSecondsUTC(sec)
}
