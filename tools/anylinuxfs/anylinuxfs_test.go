package anylinuxfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"godeep/fs/fat"
	"godeep/kernel/block"
)

const sampleDiskutilPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>AllDisks</key>
	<array>
		<string>disk0</string>
		<string>disk0s1</string>
		<string>disk0s2</string>
		<string>disk0s8</string>
		<string>disk0s9</string>
		<string>disk0s10</string>
		<string>disk0s11</string>
		<string>disk3</string>
		<string>disk3s1</string>
		<string>disk3s5</string>
	</array>
	<key>AllDisksAndPartitions</key>
	<array>
		<dict>
			<key>Content</key>
			<string>GUID_partition_scheme</string>
			<key>DeviceIdentifier</key>
			<string>disk0</string>
			<key>OSInternal</key>
			<false/>
			<key>Partitions</key>
			<array>
				<dict>
					<key>Content</key>
					<string>Apple_APFS_ISC</string>
					<key>DeviceIdentifier</key>
					<string>disk0s1</string>
					<key>DiskUUID</key>
					<string>11111111-1111-1111-1111-111111111111</string>
					<key>Size</key>
					<integer>524288000</integer>
				</dict>
				<dict>
					<key>Content</key>
					<string>Apple_APFS</string>
					<key>DeviceIdentifier</key>
					<string>disk0s2</string>
					<key>Size</key>
					<integer>400000000000</integer>
				</dict>
				<dict>
					<key>Content</key>
					<string>EFI</string>
					<key>DeviceIdentifier</key>
					<string>disk0s8</string>
					<key>MountPoint</key>
					<string></string>
					<key>Size</key>
					<integer>524288000</integer>
					<key>VolumeName</key>
					<string>EFI - ASAHI</string>
				</dict>
				<dict>
					<key>Content</key>
					<string>Linux Filesystem</string>
					<key>DeviceIdentifier</key>
					<string>disk0s9</string>
					<key>Size</key>
					<integer>1073741824</integer>
				</dict>
				<dict>
					<key>Content</key>
					<string>Microsoft Basic Data</string>
					<key>DeviceIdentifier</key>
					<string>disk0s10</string>
					<key>MountPoint</key>
					<string>/Volumes/GODEEPDATA</string>
					<key>Size</key>
					<integer>4294967296</integer>
					<key>VolumeName</key>
					<string>GODEEPDATA</string>
				</dict>
				<dict>
					<key>Content</key>
					<string>Linux Filesystem</string>
					<key>DeviceIdentifier</key>
					<string>disk0s11</string>
					<key>Size</key>
					<integer>85899345920</integer>
				</dict>
			</array>
			<key>Size</key>
			<integer>1000555581440</integer>
		</dict>
		<dict>
			<key>APFSPhysicalStores</key>
			<array>
				<dict>
					<key>DeviceIdentifier</key>
					<string>disk0s2</string>
				</dict>
			</array>
			<key>APFSVolumes</key>
			<array>
				<dict>
					<key>CapacityInUse</key>
					<integer>10737418240</integer>
					<key>DeviceIdentifier</key>
					<string>disk3s1</string>
					<key>MountPoint</key>
					<string>/</string>
					<key>OSInternal</key>
					<true/>
					<key>Size</key>
					<integer>400000000000</integer>
					<key>VolumeName</key>
					<string>Macintosh HD</string>
					<key>VolumeUUID</key>
					<string>22222222-2222-2222-2222-222222222222</string>
				</dict>
				<dict>
					<key>CapacityInUse</key>
					<integer>200000000000</integer>
					<key>DeviceIdentifier</key>
					<string>disk3s5</string>
					<key>MountPoint</key>
					<string>/System/Volumes/Data</string>
					<key>OSInternal</key>
					<false/>
					<key>Size</key>
					<integer>400000000000</integer>
					<key>VolumeName</key>
					<string>Data</string>
				</dict>
			</array>
			<key>Content</key>
			<string>EF57347C-0000-11AA-AA11-00306543ECAC</string>
			<key>DeviceIdentifier</key>
			<string>disk3</string>
			<key>OSInternal</key>
			<false/>
			<key>Size</key>
			<integer>400000000000</integer>
		</dict>
	</array>
	<key>VolumesFromDisks</key>
	<array>
		<string>GODEEPDATA</string>
		<string>Macintosh HD</string>
		<string>Data</string>
	</array>
	<key>WholeDisks</key>
	<array>
		<string>disk0</string>
		<string>disk3</string>
	</array>
</dict>
</plist>`

func TestParseDiskutilPlistAndFormat(t *testing.T) {
	dl, err := ParseDiskutilPlist([]byte(sampleDiskutilPlist))
	if err != nil {
		t.Fatalf("ParseDiskutilPlist: %v", err)
	}
	if len(dl.AllDisks) != 10 {
		t.Fatalf("got %d AllDisks, want 10", len(dl.AllDisks))
	}
	if len(dl.WholeDisks) != 2 || dl.WholeDisks[0] != "disk0" || dl.WholeDisks[1] != "disk3" {
		t.Fatalf("unexpected WholeDisks: %v", dl.WholeDisks)
	}
	if len(dl.AllDisksAndPartitions) != 2 {
		t.Fatalf("got %d disks, want 2", len(dl.AllDisksAndPartitions))
	}
	d0 := dl.AllDisksAndPartitions[0]
	if d0.DeviceIdentifier != "disk0" || len(d0.Partitions) != 6 {
		t.Fatalf("unexpected disk0: %+v", d0)
	}
	p10 := d0.Partitions[4]
	if p10.DeviceIdentifier != "disk0s10" || p10.VolumeName != "GODEEPDATA" || p10.MountPoint != "/Volumes/GODEEPDATA" {
		t.Fatalf("unexpected disk0s10: %+v", p10)
	}
	p11 := d0.Partitions[5]
	if !IsLinuxPartition(p11.Content) || p11.Size != 85899345920 {
		t.Fatalf("unexpected disk0s11: %+v", p11)
	}

	d3 := dl.AllDisksAndPartitions[1]
	if len(d3.APFSPhysicalStores) != 1 || d3.APFSPhysicalStores[0].DeviceIdentifier != "disk0s2" {
		t.Fatalf("unexpected APFS stores: %+v", d3.APFSPhysicalStores)
	}
	if len(d3.APFSVolumes) != 2 || !d3.APFSVolumes[0].OSInternal || d3.APFSVolumes[1].VolumeName != "Data" {
		t.Fatalf("unexpected APFS volumes: %+v", d3.APFSVolumes)
	}

	var buf bytes.Buffer
	if err := WriteDiskList(&buf, dl); err != nil {
		t.Fatalf("WriteDiskList: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"/dev/disk0", "/dev/disk0s8", "/dev/disk0s9", "/dev/disk0s10", "GODEEPDATA", "/dev/disk0s11", "[LINUX]", "/dev/disk3s1", "Macintosh HD", "APFS store: disk0s2"} {
		if !strings.Contains(out, want) {
			t.Errorf("formatted list missing %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, "[LINUX]"); got != 2 {
		t.Errorf("got %d [LINUX] markers, want 2:\n%s", got, out)
	}
}

func TestParseDiskutilPlistTypesAndErrors(t *testing.T) {
	xmlData := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Ratio</key><real>1.5</real>
	<key>Raw</key><data>aGVsbG8=</data>
	<key>When</key><date>2026-12-20T00:00:00Z</date>
	<key>AllDisks</key><array/>
	<key>Empty</key><string/>
</dict>
</plist>`
	dl, err := ParseDiskutilPlist([]byte(xmlData))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(dl.AllDisks) != 0 {
		t.Fatalf("expected empty AllDisks, got %v", dl.AllDisks)
	}

	for _, bad := range []string{
		"",
		"<notplist/>",
		"<plist><string>wrong</string></plist>",
		"<plist><dict><string>nokey</string></dict></plist>",
		"<plist><dict><key>x</key></dict></plist>",
		"<plist><dict><key>n</key><integer>abc</integer></dict></plist>",
	} {
		if _, err := ParseDiskutilPlist([]byte(bad)); err == nil {
			t.Errorf("expected error for %q, got nil", bad)
		}
	}
}

type byteStore []byte

func (b byteStore) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	if off >= int64(len(b)) {
		return 0, io.EOF
	}
	n := copy(p, b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (b byteStore) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > int64(len(b)) {
		return 0, io.ErrShortWrite
	}
	return copy(b[off:], p), nil
}

func makeTestFAT32(t *testing.T, label string, files map[string]string) []byte {
	t.Helper()
	// Minimum FAT32 volume (>65525 clusters at 1 sector/cluster, 512 B/sector).
	const size = 34 << 20
	buf := make(byteStore, size)
	if err := fat.Format(buf, size, label); err != nil {
		t.Fatalf("fat.Format: %v", err)
	}
	f, err := fat.NewWritable(buf, buf)
	if err != nil {
		t.Fatalf("fat.NewWritable: %v", err)
	}
	for p, content := range files {
		parts := strings.Split(p, "/")
		for i := 1; i < len(parts); i++ {
			_ = f.Mkdir(strings.Join(parts[:i], "/"))
		}
		if err := f.WriteFile(p, []byte(content)); err != nil {
			t.Fatalf("WriteFile(%q): %v", p, err)
		}
	}
	return buf
}

func TestProbeSuperblocks(t *testing.T) {
	t.Run("ext4 superblock with label", func(t *testing.T) {
		buf := make([]byte, 4096)
		binary.LittleEndian.PutUint16(buf[1024+0x38:], 0xef53)
		binary.LittleEndian.PutUint32(buf[1024+0x60:], 0x40) // extents
		copy(buf[1024+0x78:], "omarchy-root")
		info := Probe(bytes.NewReader(buf))
		if info.Type != "ext4" || info.Label != "omarchy-root" {
			t.Fatalf("got %+v, want ext4 / omarchy-root", info)
		}
	})

	t.Run("ext3 and ext2 classification fallback", func(t *testing.T) {
		ext3 := make([]byte, 4096)
		binary.LittleEndian.PutUint16(ext3[1024+0x38:], 0xef53)
		binary.LittleEndian.PutUint32(ext3[1024+0x5c:], 0x4) // has_journal
		copy(ext3[1024+0x78:], "journalvol")
		if info := Probe(bytes.NewReader(ext3)); info.Type != "ext3" || info.Label != "journalvol" {
			t.Fatalf("ext3 got %+v", info)
		}

		ext2 := make([]byte, 4096)
		binary.LittleEndian.PutUint16(ext2[1024+0x38:], 0xef53)
		copy(ext2[1024+0x78:], "plainext2")
		if info := Probe(bytes.NewReader(ext2)); info.Type != "ext2" || info.Label != "plainext2" {
			t.Fatalf("ext2 got %+v", info)
		}
	})

	t.Run("btrfs magic and label", func(t *testing.T) {
		buf := make([]byte, 0x11000)
		copy(buf[0x10040:], "_BHRfS_M")
		copy(buf[0x1012B:], "arch-btrfs\x00ignored-tail")
		info := Probe(bytes.NewReader(buf))
		if info.Type != "btrfs" || info.Label != "arch-btrfs" {
			t.Fatalf("got %+v, want btrfs / arch-btrfs", info)
		}
	})

	t.Run("luks1 and luks2", func(t *testing.T) {
		for _, tc := range []struct {
			ver      uint16
			wantType string
		}{
			{1, "luks"},
			{2, "luks2"},
		} {
			buf := make([]byte, 64)
			copy(buf[:6], []byte{'L', 'U', 'K', 'S', 0xba, 0xbe})
			binary.BigEndian.PutUint16(buf[6:8], tc.ver)
			info := Probe(bytes.NewReader(buf))
			if info.Type != tc.wantType || info.Version != int(tc.ver) || !info.Encrypted || !strings.Contains(info.Message, "LUKS") {
				t.Fatalf("ver %d got %+v", tc.ver, info)
			}
		}
	})

	t.Run("fat32", func(t *testing.T) {
		img := makeTestFAT32(t, "GODEEPDATA", nil)
		info := Probe(bytes.NewReader(img))
		if info.Type != "fat32" || info.Label != "GODEEPDATA" {
			t.Fatalf("got %+v, want fat32 / GODEEPDATA", info)
		}
	})

	t.Run("gpt 512B and 4096B", func(t *testing.T) {
		for _, bs := range []int{512, 4096} {
			data := make([]byte, 16384)
			disk, err := block.MakeGPT(4<<20, bs, []block.PartSpec{
				{Name: "linux-root", Type: block.TypeLinux, Data: data},
			})
			if err != nil {
				t.Fatalf("MakeGPT bs=%d: %v", bs, err)
			}
			info := ProbeWithSize(bytes.NewReader(disk), int64(len(disk)))
			if info.Type != "gpt" || len(info.Partitions) != 1 {
				t.Fatalf("bs=%d got %+v", bs, info)
			}
			p := info.Partitions[0]
			if p.Name != "linux-root" || p.Type != "Linux data" || p.BlockSize != bs {
				t.Fatalf("bs=%d unexpected partition %+v", bs, p)
			}
			// Also confirm Probe without explicit size derives block count from alternate LBA.
			infoNoSize := Probe(bytes.NewReader(disk))
			if infoNoSize.Type != "gpt" || len(infoNoSize.Partitions) != 1 {
				t.Fatalf("bs=%d Probe without size got %+v", bs, infoNoSize)
			}
		}
	})

	t.Run("unknown", func(t *testing.T) {
		buf := bytes.Repeat([]byte{0x42}, 8192)
		if info := Probe(bytes.NewReader(buf)); info.Type != "unknown" {
			t.Fatalf("got %+v, want unknown", info)
		}
	})
}

func TestOpenFSHooksAndErrors(t *testing.T) {
	// LUKS2 error.
	luks := make([]byte, 64)
	copy(luks[:6], []byte{'L', 'U', 'K', 'S', 0xba, 0xbe})
	binary.BigEndian.PutUint16(luks[6:8], 2)
	if _, _, err := OpenFS(bytes.NewReader(luks), OpenOptions{}); err == nil || !strings.Contains(err.Error(), "LUKS2") {
		t.Fatalf("expected LUKS2 error, got %v", err)
	}

	// Btrfs unregistered vs registered opener with offset handling.
	const partOff = 4096
	raw := make([]byte, partOff+0x11000)
	copy(raw[partOff+0x10040:], "_BHRfS_M")
	copy(raw[partOff+0x1012B:], "root-btrfs")

	RegisterOpener("btrfs", nil)
	if _, _, err := OpenFS(bytes.NewReader(raw), OpenOptions{Offset: partOff}); err == nil || !strings.Contains(err.Error(), "btrfs") {
		t.Fatalf("expected unregistered btrfs error, got %v", err)
	}

	t.Cleanup(func() { RegisterOpener("btrfs", nil) })
	var gotOpts OpenOptions
	var gotMagic [8]byte
	RegisterOpener("btrfs", func(r io.ReaderAt, opts OpenOptions) (fs.FS, error) {
		gotOpts = opts
		_, _ = r.ReadAt(gotMagic[:], 0x10040)
		return fstest.MapFS{
			"hello.txt": {Data: []byte("from-btrfs")},
		}, nil
	})
	fsys, info, err := OpenFS(bytes.NewReader(raw), OpenOptions{Subvol: "@home", Offset: partOff})
	if err != nil {
		t.Fatalf("OpenFS registered btrfs: %v", err)
	}
	if info.Type != "btrfs" || info.Label != "root-btrfs" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if gotOpts.Subvol != "@home" || gotOpts.Offset != 0 {
		t.Fatalf("opener received opts %+v, want Subvol=@home Offset=0", gotOpts)
	}
	if string(gotMagic[:]) != "_BHRfS_M" {
		t.Fatalf("opener did not see offset-adjusted reader, magic=%q", gotMagic[:])
	}
	b, err := fs.ReadFile(fsys, "hello.txt")
	if err != nil || string(b) != "from-btrfs" {
		t.Fatalf("ReadFile got %q err=%v", b, err)
	}
}

type sectorCheckedReader struct {
	data  []byte
	align int64
	calls atomic.Int64
	bad   atomic.Bool
}

func (s *sectorCheckedReader) ReadAt(p []byte, off int64) (int, error) {
	s.calls.Add(1)
	if off < 0 || off%s.align != 0 || int64(len(p))%s.align != 0 {
		s.bad.Store(true)
		return 0, errors.New("unaligned read")
	}
	if off >= int64(len(s.data)) {
		return 0, io.EOF
	}
	n := copy(p, s.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestAlignedReaderAt(t *testing.T) {
	// Deliberately non-multiple of 4096 (300 KiB + 123 bytes) to exercise partial EOF.
	const total = 300*1024 + 123
	src := make([]byte, total)
	for i := range src {
		src[i] = byte((i*31 + 17) & 0xff)
	}
	backing := &sectorCheckedReader{data: src, align: DefaultAlign}
	ar := newAlignedReaderAt(backing, DefaultAlign)

	// Negative offset and empty read.
	if _, err := ar.ReadAt(make([]byte, 4), -1); err == nil {
		t.Fatal("expected error for negative offset")
	}
	if n, err := ar.ReadAt(nil, 0); n != 0 || err != nil {
		t.Fatalf("empty read got %d, %v", n, err)
	}

	// Unaligned single-byte and cross-sector reads.
	cases := [][2]int64{
		{0, 1},
		{13, 17},
		{4090, 20},
		{4095, 4098},
		{8192, 4096},
		{0, 280 * 1024},         // multi-batch aligned read
		{137, 270 * 1024},       // multi-batch unaligned read
		{total - 50, 50},        // exact end inside partial final block
		{total - 50, 100},       // crosses EOF inside partial final block
		{total, 16},             // starts at EOF
		{total + 4096, 16},      // past EOF
		{total - 9000, 12000},   // batch crossing EOF
	}
	for _, tc := range cases {
		off, length := tc[0], tc[1]
		buf := make([]byte, length)
		n, err := ar.ReadAt(buf, off)
		var wantN int
		var wantEOF bool
		if off >= total {
			wantN = 0
			wantEOF = true
		} else if off+length > total {
			wantN = int(total - off)
			wantEOF = true
		} else {
			wantN = int(length)
		}
		if n != wantN {
			t.Fatalf("ReadAt(off=%d, len=%d) n=%d, want %d (err=%v)", off, length, n, wantN, err)
		}
		if wantEOF && !errors.Is(err, io.EOF) {
			t.Fatalf("ReadAt(off=%d, len=%d) err=%v, want io.EOF", off, length, err)
		}
		if !wantEOF && err != nil {
			t.Fatalf("ReadAt(off=%d, len=%d) unexpected err=%v", off, length, err)
		}
		if n > 0 && !bytes.Equal(buf[:n], src[off:off+int64(n)]) {
			t.Fatalf("ReadAt(off=%d, len=%d) data mismatch", off, length)
		}
	}

	// Cache hit check: repeated small reads in same block do not issue extra backing reads.
	before := backing.calls.Load()
	small := make([]byte, 32)
	for i := 0; i < 20; i++ {
		if _, err := ar.ReadAt(small, 50+int64(i*7)); err != nil {
			t.Fatalf("cached read %d: %v", i, err)
		}
	}
	if backing.calls.Load() != before {
		t.Fatalf("expected cache hits; backing calls went %d -> %d", before, backing.calls.Load())
	}

	// Concurrent reads across all blocks (exercises LRU eviction under -race).
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			buf := make([]byte, 513)
			for i := 0; i < 120; i++ {
				off := int64((id*997 + i*4099) % (total - 513))
				n, err := ar.ReadAt(buf, off)
				if err != nil || n != len(buf) {
					t.Errorf("concurrent read failed: n=%d err=%v", n, err)
					return
				}
				if !bytes.Equal(buf, src[off:off+int64(n)]) {
					t.Errorf("concurrent data mismatch at off=%d", off)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	if backing.bad.Load() {
		t.Fatal("observed unaligned read against backing reader")
	}

	// offsetReaderAt bounds.
	or, err := newOffsetReaderAt(ar, 100)
	if err != nil {
		t.Fatalf("newOffsetReaderAt: %v", err)
	}
	if _, err := or.ReadAt(make([]byte, 4), math.MaxInt64-10); err == nil {
		t.Fatal("expected overflow error")
	}
	if _, err := newOffsetReaderAt(ar, -1); err == nil {
		t.Fatal("expected negative base error")
	}
}

func TestCLIBrowseAndCopyRealFAT32AndGPT(t *testing.T) {
	fatData := makeTestFAT32(t, "MYVOL", map[string]string{
		"readme.txt":      "hello anylinuxfs\n",
		"etc/config.toml": "mode = \"readonly\"\n",
		"etc/sub/a.txt":   "nested content",
	})
	dir := t.TempDir()
	fatPath := filepath.Join(dir, "fat32.bin")
	if err := os.WriteFile(fatPath, fatData, 0o600); err != nil {
		t.Fatalf("write fat32.bin: %v", err)
	}

	ctx := context.Background()

	// probe
	var out, errBuf bytes.Buffer
	if err := Run(ctx, []string{"probe", fatPath}, &out, &errBuf); err != nil {
		t.Fatalf("probe: %v (%s)", err, errBuf.String())
	}
	if !strings.Contains(out.String(), "type: fat32") || !strings.Contains(out.String(), "label: MYVOL") {
		t.Fatalf("unexpected probe output:\n%s", out.String())
	}

	// ls root
	out.Reset()
	if err := Run(ctx, []string{"ls", fatPath, "/"}, &out, &errBuf); err != nil {
		t.Fatalf("ls root: %v", err)
	}
	if !strings.Contains(out.String(), "readme.txt") || !strings.Contains(out.String(), "etc") {
		t.Fatalf("unexpected ls output:\n%s", out.String())
	}

	// cat
	out.Reset()
	if err := Run(ctx, []string{"cat", fatPath, "/readme.txt"}, &out, &errBuf); err != nil {
		t.Fatalf("cat: %v", err)
	}
	if out.String() != "hello anylinuxfs\n" {
		t.Fatalf("cat got %q", out.String())
	}

	// cp single file
	dstFile := filepath.Join(dir, "out-readme.txt")
	if err := Run(ctx, []string{"cp", fatPath, "/readme.txt", dstFile}, &out, &errBuf); err != nil {
		t.Fatalf("cp file: %v", err)
	}
	got, err := os.ReadFile(dstFile)
	if err != nil || string(got) != "hello anylinuxfs\n" {
		t.Fatalf("copied file got %q err=%v", got, err)
	}

	// cp dir without -r must fail.
	if err := Run(ctx, []string{"cp", fatPath, "/etc", filepath.Join(dir, "faildir")}, &out, &errBuf); err == nil {
		t.Fatal("expected cp dir without -r to fail")
	}

	// cp -r directory tree.
	dstTree := filepath.Join(dir, "copied-etc")
	if err := Run(ctx, []string{"cp", "-r", fatPath, "/etc", dstTree}, &out, &errBuf); err != nil {
		t.Fatalf("cp -r: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dstTree, "config.toml")); err != nil || string(b) != "mode = \"readonly\"\n" {
		t.Fatalf("config.toml got %q err=%v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(dstTree, "sub", "a.txt")); err != nil || string(b) != "nested content" {
		t.Fatalf("sub/a.txt got %q err=%v", b, err)
	}

	// Whole-disk GPT containing FAT32 at 1 MiB offset.
	gptData, err := block.MakeGPT(38<<20, 512, []block.PartSpec{
		{Name: "data", Type: block.TypeBasicData, Data: fatData},
	})
	if err != nil {
		t.Fatalf("MakeGPT: %v", err)
	}
	gptPath := filepath.Join(dir, "disk.bin")
	if err := os.WriteFile(gptPath, gptData, 0o600); err != nil {
		t.Fatalf("write disk.bin: %v", err)
	}

	out.Reset()
	if err := Run(ctx, []string{"probe", gptPath}, &out, &errBuf); err != nil {
		t.Fatalf("probe gpt: %v", err)
	}
	if !strings.Contains(out.String(), "type: gpt") || !strings.Contains(out.String(), "1048576") {
		t.Fatalf("unexpected gpt probe output:\n%s", out.String())
	}

	out.Reset()
	if err := Run(ctx, []string{"cat", "--offset", "1048576", gptPath, "etc/sub/a.txt"}, &out, &errBuf); err != nil {
		t.Fatalf("cat gpt --offset: %v", err)
	}
	if out.String() != "nested content" {
		t.Fatalf("cat gpt got %q", out.String())
	}
}

func TestControlSocketStatusAndUnmount(t *testing.T) {
	// Keep directory path short so Unix domain socket paths stay well under macOS 104-byte sun_path limit.
	ctrlDir, err := os.MkdirTemp("", "alfs-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ctrlDir) })
	t.Setenv("GODEEP_ANYLINUXFS_DIR", ctrlDir)

	// Place an unrelated non-socket file matching the naming pattern to ensure status skips it gracefully.
	if err := os.WriteFile(filepath.Join(ctrlDir, "anylinuxfs-deadbeef.sock"), []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale marker: %v", err)
	}

	var unmounted1, unmounted2 atomic.Int32
	s1, err := startControlServer(ctrlDir, MountStatus{
		ID:         "1111aaaa",
		Device:     "/dev/disk0s11",
		FSType:     "btrfs",
		Subvol:     "@",
		Label:      "omarchy",
		Mountpoint: "/Volumes/omarchy",
		Port:       12345,
		PID:        4242,
		MountedAt:  time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC),
	}, func() error {
		unmounted1.Add(1)
		return nil
	})
	if err != nil {
		t.Fatalf("startControlServer s1: %v", err)
	}
	defer s1.Close()

	s2, err := startControlServer(ctrlDir, MountStatus{
		ID:         "2222bbbb",
		Device:     "/dev/disk0s9",
		FSType:     "ext4",
		Label:      "boot",
		Mountpoint: "/Volumes/boot",
		Port:       12346,
		PID:        4243,
		MountedAt:  time.Date(2026, 12, 20, 15, 1, 0, 0, time.UTC),
	}, func() error {
		unmounted2.Add(1)
		return nil
	})
	if err != nil {
		t.Fatalf("startControlServer s2: %v", err)
	}
	defer s2.Close()

	// Verify direct control socket RPC works and surface any dial error.
	resp, err := callControlSocket(s1.path, "status")
	if err != nil || !resp.OK || resp.Status == nil {
		t.Fatalf("callControlSocket(%s): resp=%+v err=%v", s1.path, resp, err)
	}

	ctx := context.Background()
	var out, errBuf bytes.Buffer
	if err := Run(ctx, []string{"status"}, &out, &errBuf); err != nil {
		t.Fatalf("status: %v", err)
	}
	statusOut := out.String()
	for _, want := range []string{"/dev/disk0s11", "btrfs", "@", "/Volumes/omarchy", "12345", "/dev/disk0s9", "ext4", "/Volumes/boot", "12346"} {
		if !strings.Contains(statusOut, want) {
			t.Errorf("status missing %q:\n%s", want, statusOut)
		}
	}

	// Unmount a single mount by mountpoint.
	out.Reset()
	if err := Run(ctx, []string{"unmount", "/Volumes/omarchy"}, &out, &errBuf); err != nil {
		t.Fatalf("unmount /Volumes/omarchy: %v", err)
	}
	if unmounted1.Load() != 1 || unmounted2.Load() != 0 {
		t.Fatalf("unmount counts: s1=%d s2=%d, want 1, 0", unmounted1.Load(), unmounted2.Load())
	}
	_ = s1.Close()

	// Unmount remaining via "all".
	out.Reset()
	if err := Run(ctx, []string{"unmount", "all"}, &out, &errBuf); err != nil {
		t.Fatalf("unmount all: %v", err)
	}
	if unmounted2.Load() != 1 {
		t.Fatalf("unmount count s2=%d, want 1", unmounted2.Load())
	}
	_ = s2.Close()

	// Status when empty.
	out.Reset()
	if err := Run(ctx, []string{"status"}, &out, &errBuf); err != nil {
		t.Fatalf("empty status: %v", err)
	}
	if !strings.Contains(out.String(), "no active anylinuxfs mounts") {
		t.Fatalf("unexpected empty status: %q", out.String())
	}

	// Propagate unmount error.
	sErr, err := startControlServer(ctrlDir, MountStatus{
		ID:         "3333cccc",
		Device:     "/dev/disk0s12",
		FSType:     "ext4",
		Label:      "busy",
		Mountpoint: "/Volumes/busy",
		Port:       12347,
		PID:        4244,
		MountedAt:  time.Now().UTC(),
	}, func() error {
		return errors.New("resource busy")
	})
	if err != nil {
		t.Fatalf("startControlServer sErr: %v", err)
	}
	defer sErr.Close()

	if err := Run(ctx, []string{"unmount", "/dev/disk0s12"}, &out, &errBuf); err == nil || !strings.Contains(err.Error(), "resource busy") {
		t.Fatalf("expected resource busy error, got %v", err)
	}
}

func TestCleanFSPathAndSanitize(t *testing.T) {
	okCases := map[string]string{
		"":           ".",
		"/":          ".",
		".":          ".",
		"/foo/bar":   "foo/bar",
		"foo//bar/":  "foo/bar",
		"/a/b/../c":  "a/c",
	}
	for in, want := range okCases {
		got, err := cleanFSPath(in)
		if err != nil || got != want {
			t.Errorf("cleanFSPath(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	for _, bad := range []string{"..", "../etc/passwd", "/../../root"} {
		if got, err := cleanFSPath(bad); err == nil {
			t.Errorf("cleanFSPath(%q) = %q, want error", bad, got)
		}
	}
	if got := sanitizeVolumeLabel("  my/sub:vol\\name  "); got != "my-sub-vol-name" {
		t.Errorf("sanitizeVolumeLabel = %q", got)
	}
	if got := sanitizeVolumeLabel(".."); got != "linux-volume" {
		t.Errorf("sanitizeVolumeLabel(..) = %q", got)
	}
}

func TestCopyFromFSSymlink(t *testing.T) {
	fsys := fstest.MapFS{
		"dir/real.txt": {Data: []byte("target-data"), Mode: 0o644},
		"dir/link.txt": {Data: []byte("real.txt"), Mode: fs.ModeSymlink | 0o777},
	}
	dst := filepath.Join(t.TempDir(), "out")
	var errBuf bytes.Buffer
	if err := copyFromFS(fsys, "dir", dst, true, &errBuf); err != nil {
		t.Fatalf("copyFromFS: %v (%s)", err, errBuf.String())
	}
	linkTarget, err := os.Readlink(filepath.Join(dst, "link.txt"))
	if err != nil || linkTarget != "real.txt" {
		t.Fatalf("Readlink got %q err=%v", linkTarget, err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "real.txt"))
	if err != nil || string(data) != "target-data" {
		t.Fatalf("real.txt got %q err=%v", data, err)
	}
}
