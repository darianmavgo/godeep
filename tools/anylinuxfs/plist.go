package anylinuxfs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
)

// DiskList represents the structured output of macOS `diskutil list -plist`.
type DiskList struct {
	AllDisks              []string
	AllDisksAndPartitions []DiskEntry
	WholeDisks            []string
	VolumesFromDisks      []string
}

// DiskEntry describes a whole disk (or APFS container disk) from `diskutil list -plist`.
type DiskEntry struct {
	Content            string
	DeviceIdentifier   string
	DiskUUID           string
	MountPoint         string
	OSInternal         bool
	Size               int64
	VolumeName         string
	VolumeUUID         string
	Partitions         []PartitionEntry
	APFSVolumes        []APFSVolumeEntry
	APFSPhysicalStores []APFSStoreEntry
}

// PartitionEntry describes a partition inside a DiskEntry.
type PartitionEntry struct {
	Content          string
	DeviceIdentifier string
	DiskUUID         string
	MountPoint       string
	Size             int64
	VolumeName       string
	VolumeUUID       string
}

// APFSVolumeEntry describes a volume inside an APFS container disk.
type APFSVolumeEntry struct {
	CapacityInUse    int64
	DeviceIdentifier string
	DiskUUID         string
	MountPoint       string
	OSInternal       bool
	Size             int64
	VolumeName       string
	VolumeUUID       string
}

// APFSStoreEntry describes a physical store backing an APFS container disk.
type APFSStoreEntry struct {
	DeviceIdentifier string
}

// IsLinuxPartition reports whether a diskutil Content string identifies a Linux partition.
func IsLinuxPartition(content string) bool {
	c := strings.TrimSpace(content)
	lc := strings.ToLower(c)
	return lc == "linux filesystem" ||
		lc == "linux" ||
		lc == "linux swap" ||
		lc == "linux_lvm" ||
		lc == "linux lvm" ||
		strings.EqualFold(c, "0FC63DAF-8483-4772-8E79-3D69D8477DE4")
}

// ListDisks runs `diskutil list -plist` on macOS and parses the XML output.
func ListDisks(ctx context.Context) (*DiskList, error) {
	if runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("anylinuxfs: disk discovery via diskutil is only supported on macOS (current OS: %s)", runtime.GOOS)
	}
	cmd := exec.CommandContext(ctx, "diskutil", "list", "-plist")
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("anylinuxfs: diskutil list -plist: %w: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("anylinuxfs: diskutil list -plist: %w", err)
	}
	return ParseDiskutilPlist(out)
}

// ParseDiskutilPlist parses macOS `diskutil list -plist` XML using pure-Go encoding/xml.
func ParseDiskutilPlist(data []byte) (*DiskList, error) {
	root, err := parsePlistValue(data)
	if err != nil {
		return nil, fmt.Errorf("anylinuxfs: parse diskutil plist: %w", err)
	}
	m, ok := root.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("anylinuxfs: expected top-level plist dict, got %T", root)
	}
	dl := &DiskList{
		AllDisks:         asStringSlice(m["AllDisks"]),
		WholeDisks:       asStringSlice(m["WholeDisks"]),
		VolumesFromDisks: asStringSlice(m["VolumesFromDisks"]),
	}
	for _, raw := range asAnySlice(m["AllDisksAndPartitions"]) {
		dm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		entry := DiskEntry{
			Content:          asString(dm["Content"]),
			DeviceIdentifier: asString(dm["DeviceIdentifier"]),
			DiskUUID:         asString(dm["DiskUUID"]),
			MountPoint:       asString(dm["MountPoint"]),
			OSInternal:       asBool(dm["OSInternal"]),
			Size:             asInt64(dm["Size"]),
			VolumeName:       asString(dm["VolumeName"]),
			VolumeUUID:       asString(dm["VolumeUUID"]),
		}
		for _, pr := range asAnySlice(dm["Partitions"]) {
			pm, ok := pr.(map[string]any)
			if !ok {
				continue
			}
			entry.Partitions = append(entry.Partitions, PartitionEntry{
				Content:          asString(pm["Content"]),
				DeviceIdentifier: asString(pm["DeviceIdentifier"]),
				DiskUUID:         asString(pm["DiskUUID"]),
				MountPoint:       asString(pm["MountPoint"]),
				Size:             asInt64(pm["Size"]),
				VolumeName:       asString(pm["VolumeName"]),
				VolumeUUID:       asString(pm["VolumeUUID"]),
			})
		}
		for _, vr := range asAnySlice(dm["APFSVolumes"]) {
			vm, ok := vr.(map[string]any)
			if !ok {
				continue
			}
			entry.APFSVolumes = append(entry.APFSVolumes, APFSVolumeEntry{
				CapacityInUse:    asInt64(vm["CapacityInUse"]),
				DeviceIdentifier: asString(vm["DeviceIdentifier"]),
				DiskUUID:         asString(vm["DiskUUID"]),
				MountPoint:       asString(vm["MountPoint"]),
				OSInternal:       asBool(vm["OSInternal"]),
				Size:             asInt64(vm["Size"]),
				VolumeName:       asString(vm["VolumeName"]),
				VolumeUUID:       asString(vm["VolumeUUID"]),
			})
		}
		for _, sr := range asAnySlice(dm["APFSPhysicalStores"]) {
			sm, ok := sr.(map[string]any)
			if !ok {
				continue
			}
			entry.APFSPhysicalStores = append(entry.APFSPhysicalStores, APFSStoreEntry{
				DeviceIdentifier: asString(sm["DeviceIdentifier"]),
			})
		}
		dl.AllDisksAndPartitions = append(dl.AllDisksAndPartitions, entry)
	}
	return dl, nil
}

// WriteDiskList formats dl into a human-readable table, highlighting Linux partitions.
func WriteDiskList(w io.Writer, dl *DiskList) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE\tTYPE\tSIZE\tNAME\tMOUNTPOINT\tNOTE")
	for _, d := range dl.AllDisksAndPartitions {
		dev := "/dev/" + d.DeviceIdentifier
		note := ""
		if len(d.APFSPhysicalStores) > 0 {
			stores := make([]string, 0, len(d.APFSPhysicalStores))
			for _, s := range d.APFSPhysicalStores {
				stores = append(stores, s.DeviceIdentifier)
			}
			note = "APFS store: " + strings.Join(stores, ",")
		} else if IsLinuxPartition(d.Content) {
			note = "[LINUX]"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			dev,
			dashIfEmpty(d.Content),
			FormatBytes(d.Size),
			dashIfEmpty(d.VolumeName),
			dashIfEmpty(d.MountPoint),
			note,
		)
		for _, p := range d.Partitions {
			pNote := ""
			if IsLinuxPartition(p.Content) {
				pNote = "[LINUX]"
			}
			fmt.Fprintf(tw, "  /dev/%s\t%s\t%s\t%s\t%s\t%s\n",
				p.DeviceIdentifier,
				dashIfEmpty(p.Content),
				FormatBytes(p.Size),
				dashIfEmpty(p.VolumeName),
				dashIfEmpty(p.MountPoint),
				pNote,
			)
		}
		for _, v := range d.APFSVolumes {
			vNote := "APFS volume"
			if v.OSInternal {
				vNote = "APFS volume (internal)"
			}
			fmt.Fprintf(tw, "  /dev/%s\t%s\t%s\t%s\t%s\t%s\n",
				v.DeviceIdentifier,
				"APFS Volume",
				FormatBytes(v.Size),
				dashIfEmpty(v.VolumeName),
				dashIfEmpty(v.MountPoint),
				vNote,
			)
		}
	}
	return tw.Flush()
}

// FormatBytes formats a byte count using binary IEC units.
func FormatBytes(n int64) string {
	if n < 0 {
		return "0 B"
	}
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
		tib = 1024 * gib
	)
	switch {
	case n >= tib:
		return fmt.Sprintf("%.1f TiB", float64(n)/float64(tib))
	case n >= gib:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(gib))
	case n >= mib:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(mib))
	case n >= kib:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(kib))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func dashIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func parsePlistValue(data []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "plist" {
			return nil, fmt.Errorf("unexpected root element <%s>", se.Name.Local)
		}
		val, ok, err := decodeNextPlistNode(dec)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("empty plist document")
		}
		return val, nil
	}
}

func decodeNextPlistNode(dec *xml.Decoder) (any, bool, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, false, nil
			}
			return nil, false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			v, err := decodePlistElement(dec, t.Name.Local)
			return v, true, err
		case xml.EndElement:
			return nil, false, nil
		}
	}
}

func decodePlistElement(dec *xml.Decoder, tag string) (any, error) {
	switch tag {
	case "dict":
		m := make(map[string]any)
		for {
			keyTok, err := nextStartOrEnd(dec, "dict")
			if err != nil {
				return nil, err
			}
			if keyTok == nil {
				return m, nil
			}
			if keyTok.Name.Local != "key" {
				return nil, fmt.Errorf("expected <key> inside <dict>, got <%s>", keyTok.Name.Local)
			}
			key, err := readElementText(dec, "key")
			if err != nil {
				return nil, err
			}
			val, ok, err := decodeNextPlistNode(dec)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, fmt.Errorf("missing value for plist key %q", key)
			}
			m[key] = val
		}
	case "array":
		var items []any
		for {
			val, ok, err := decodeNextPlistNode(dec)
			if err != nil {
				return nil, err
			}
			if !ok {
				return items, nil
			}
			items = append(items, val)
		}
	case "string", "date":
		return readElementText(dec, tag)
	case "integer":
		s, err := readElementText(dec, tag)
		if err != nil {
			return nil, err
		}
		v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q: %w", s, err)
		}
		return v, nil
	case "real":
		s, err := readElementText(dec, tag)
		if err != nil {
			return nil, err
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid real %q: %w", s, err)
		}
		return v, nil
	case "true":
		if _, err := readElementText(dec, tag); err != nil {
			return nil, err
		}
		return true, nil
	case "false":
		if _, err := readElementText(dec, tag); err != nil {
			return nil, err
		}
		return false, nil
	case "data":
		s, err := readElementText(dec, tag)
		if err != nil {
			return nil, err
		}
		cleaned := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, s)
		return base64.StdEncoding.DecodeString(cleaned)
	default:
		// Skip unrecognized elements cleanly.
		if err := dec.Skip(); err != nil {
			return nil, err
		}
		return nil, nil
	}
}

func nextStartOrEnd(dec *xml.Decoder, endTag string) (*xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			se := t
			return &se, nil
		case xml.EndElement:
			if t.Name.Local == endTag {
				return nil, nil
			}
			return nil, fmt.Errorf("unexpected closing tag </%s>, expected </%s>", t.Name.Local, endTag)
		}
	}
}

func readElementText(dec *xml.Decoder, tag string) (string, error) {
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.EndElement:
			if t.Name.Local != tag {
				return "", fmt.Errorf("unexpected closing tag </%s>, expected </%s>", t.Name.Local, tag)
			}
			return b.String(), nil
		case xml.StartElement:
			return "", fmt.Errorf("unexpected nested tag <%s> inside <%s>", t.Name.Local, tag)
		}
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asInt64(v any) int64 {
	n, _ := v.(int64)
	return n
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func asAnySlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asStringSlice(v any) []string {
	raw := asAnySlice(v)
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
