// Command m1n1boot makes m1n1 boot godeep directly, without U-Boot.
//
// An Asahi boot partition holds m1n1/boot.bin, which is m1n1 stage 2 followed
// by its payloads, concatenated:
//
//	m1n1.bin | [config lines] | *.dtb | gzip(u-boot-nodtb.bin)
//
// m1n1 walks the payloads, picks the device tree for this Mac and boots the
// last one, a kernel Image (U-Boot is built as one). This tool keeps
// everything before that gzipped Image and puts gzip(godeep Image) in its place,
// so choosing "godeep" at startup boots godeep no matter what U-Boot would have
// scanned (on a Mac with Omarchy, U-Boot finds Omarchy's ESP first).
//
// With -logo it also puts a custom logo payload (assets/logo/m1n1.logo, from
// tools/mklogo) first among the payloads, where m1n1 looks for one, so m1n1
// draws the godeep logo instead of its built-in one. That needs the
// "AURALOAD" load header of Omarchy's m1n1 (omacom/m1n1), which gives the
// image's size: where the payloads start. Without it the logo is left out.
//
//	go run ./tools/m1n1boot -base boot.bin.uboot -kernel bin/godeep-arm64/godeep-applem1.img -logo assets/logo/m1n1.logo -o boot.bin
//	go run ./tools/m1n1boot -info boot.bin
//
// Boot slots (docs/mac/DevStation.md): with -boot instead of -kernel the
// boot.bin carries no kernel, only a "boot=" line, and m1n1 (Omarchy's
// aurora fork, src/boot_storage.c) loads the kernel and device tree from a
// FAT partition on the internal SSD:
//
//	boot=<GPT partition UUID>;<Image or Image.gz>;<dtb>;-
//
// so a new kernel is installed by writing files on that partition, with no
// change to the boot partition. -dtb extracts the device tree m1n1 would
// pick for a machine (its compatible, e.g. apple,j316s) to put beside it:
//
//	go run ./tools/m1n1boot -base boot.bin.uboot -dtb apple,j316s -o j316s.dtb
//	go run ./tools/m1n1boot -base boot.bin.uboot -boot "UUID;godeep/latest/Image.gz;godeep/latest/board.dtb;-" -logo assets/logo/m1n1.logo -o latest.bin
package m1n1boot

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"godeep/kernel/fdt"
)

const (
	imageMagic    = 0x644d5241 // "ARM\x64" at offset 0x38 of an arm64 Image
	maxPayload    = 256 << 20  // decompression limit when probing
	imageHdrBytes = 64

	// m1n1's load header (omacom/m1n1 src/start.S, chainload.h): "AURALOAD",
	// version, flags, then the image footprint (_end - _base), which is
	// where m1n1 looks for its first payload (_payload_start).
	loadHdrOff       = 0x808
	loadHdrMagic     = "AURALOAD"
	loadHdrFootprint = loadHdrOff + 16

	// m1n1's custom logo payload (src/payload.c): this magic, then a
	// 256x256 and a 128x128 image, 4 bytes a pixel (R, G, B, unused).
	logoMagic = "m1n1_logo_256128"
	logoSize  = len(logoMagic) + 4*(256*256+128*128)
)

func Main() {
	base := flag.String("base", "", "m1n1 boot.bin whose last payload is a gzipped kernel Image (U-Boot)")
	kernel := flag.String("kernel", "", "godeep arm64 Image (bin/godeep-arm64/godeep-applem1.img)")
	out := flag.String("o", "", "output boot.bin")
	info := flag.String("info", "", "describe a boot.bin's kernel payload and exit")
	bootargs := flag.String("bootargs", "", "kernel arguments for /chosen/bootargs (e.g. godeep.nosmp): a chosen.bootargs= line m1n1 reads before the kernel")
	logoFile := flag.String("logo", "", "m1n1 custom logo payload (assets/logo/m1n1.logo, make logo) for m1n1 to draw instead of its own")
	bootSpec := flag.String("boot", "", "instead of -kernel: m1n1 loads the kernel from storage, boot=PARTUUID;IMAGE;DTB;- (docs/mac/DevStation.md)")
	dtbCompat := flag.String("dtb", "", "write the base's device tree for this machine compatible (e.g. apple,j316s) to -o and exit")
	flag.Parse()

	if *dtbCompat != "" {
		if *base == "" || *out == "" {
			flag.Usage()
			os.Exit(2)
		}
		b, err := os.ReadFile(*base)
		check(err)
		d, err := findDTB(b, *dtbCompat)
		check(err)
		check(os.WriteFile(*out, d, 0o644))
		fmt.Printf("%s: %s device tree, %d bytes\n", *out, *dtbCompat, len(d))
		return
	}

	if *info != "" {
		data, err := os.ReadFile(*info)
		check(err)
		if spec, off, ok := findBootSpec(data); ok {
			fmt.Printf("%s: m1n1 (%s) + payloads %d bytes, no kernel: boot=%s, storage\n", *info, describeLogo(data, off), off, spec)
			return
		}
		p, err := findKernel(data)
		check(err)
		// The kernel's name stays last: install scripts match "*, U-Boot".
		fmt.Printf("%s: m1n1 (%s) + payloads %d bytes, kernel payload at %#x: %d bytes gzipped, %d bytes Image, %s\n",
			*info, describeLogo(data, p.Off), p.Off, p.Off, p.Compressed, len(p.Image), identify(p.Image))
		return
	}
	if *base == "" || (*kernel == "") == (*bootSpec == "") || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	b, err := os.ReadFile(*base)
	check(err)
	var logo []byte
	if *logoFile != "" {
		logo, err = os.ReadFile(*logoFile)
		check(err)
	}
	if *bootSpec != "" {
		res, kept, logoNote, err := buildBoot(b, *bootSpec, *bootargs, logo)
		check(err)
		check(os.WriteFile(*out, res, 0o644))
		fmt.Printf("%s: m1n1 + payloads from %s (%d bytes) + boot=%s = %d bytes; %s\n", *out, *base, kept, *bootSpec, len(res), logoNote)
		return
	}
	k, err := os.ReadFile(*kernel)
	check(err)
	res, kept, logoNote, err := build(b, k, *bootargs, logo)
	check(err)
	check(os.WriteFile(*out, res, 0o644))
	fmt.Printf("%s: m1n1 + payloads from %s (%d bytes) + gzip(%s) = %d bytes; %s\n", *out, *base, kept, *kernel, len(res), logoNote)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "m1n1boot:", err)
		os.Exit(1)
	}
}

// payload is the gzipped kernel Image at the end of a boot.bin.
type payload struct {
	Off        int    // where the gzip stream starts (= length of what's kept)
	Compressed int    // gzip stream length
	Image      []byte // decompressed
}

// findKernel finds the first gzip stream that decompresses to an arm64 Image
// and runs to the end of the file (only zero padding may follow).
func findKernel(data []byte) (payload, error) {
	for i := 0; i+3 <= len(data); i++ {
		if data[i] != 0x1f || data[i+1] != 0x8b || data[i+2] != 0x08 {
			continue
		}
		r := bytes.NewReader(data[i:]) // a ByteReader, so gzip reads no further than its stream
		zr, err := gzip.NewReader(r)
		if err != nil {
			continue
		}
		zr.Multistream(false)
		img, err := io.ReadAll(io.LimitReader(zr, maxPayload))
		if err != nil || !isImage(img) {
			continue
		}
		end := len(data) - r.Len()
		if !allZero(data[end:]) {
			continue
		}
		return payload{Off: i, Compressed: end - i, Image: img}, nil
	}
	return payload{}, errors.New("no gzipped arm64 kernel Image at the end of this boot.bin (is it m1n1's?)")
}

func isImage(b []byte) bool {
	return len(b) >= imageHdrBytes && binary.LittleEndian.Uint32(b[0x38:]) == imageMagic
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// identify tells U-Boot from godeep by a string each carries.
func identify(img []byte) string {
	switch {
	case bytes.Contains(img, []byte("godeep")):
		return "godeep"
	case bytes.Contains(img, []byte("U-Boot")):
		return "U-Boot"
	}
	return "unknown kernel"
}

// m1n1End returns where m1n1's image ends in a boot.bin, which is where its
// payloads start, from its load header; ok is false for an m1n1 without one.
func m1n1End(data []byte, limit int) (int, bool) {
	if len(data) < loadHdrFootprint+8 || string(data[loadHdrOff:loadHdrOff+len(loadHdrMagic)]) != loadHdrMagic {
		return 0, false
	}
	end := binary.LittleEndian.Uint64(data[loadHdrFootprint:])
	if end < loadHdrFootprint+8 || end > uint64(limit) {
		return 0, false
	}
	return int(end), true
}

// hasLogo reports whether a custom logo payload starts at off.
func hasLogo(data []byte, off int) bool {
	return off+logoSize <= len(data) && string(data[off:off+len(logoMagic)]) == logoMagic
}

// describeLogo says which logo m1n1 will draw for a boot.bin.
func describeLogo(data []byte, kernelOff int) string {
	end, ok := m1n1End(data, kernelOff)
	switch {
	case !ok:
		return "logo: unknown (no AURALOAD header in m1n1)"
	case hasLogo(data, end):
		return "logo: custom payload"
	}
	return "logo: m1n1's built-in"
}

// prefix is what build and buildBoot keep of base: m1n1 and its payloads
// before the kernel (or before a prior boot= spec when rebasing latest.bin or
// slot-*.bin), with logo (if any) right after m1n1, replacing one already there.
// It also returns how many bytes of base that was and a note on the logo.
func prefix(base []byte, bootargs string, logo []byte) ([]byte, int, string, error) {
	if strings.ContainsAny(bootargs, "\n\x00") {
		return nil, 0, "", errors.New("bootargs: one line, no NUL")
	}
	if len(logo) > 0 && (len(logo) != logoSize || !hasLogo(logo, 0)) {
		return nil, 0, "", fmt.Errorf("logo: not an m1n1 custom logo payload (%d bytes starting %q; make logo writes one)", logoSize, logoMagic)
	}
	payloadOff := 0
	if p, err := findKernel(base); err == nil {
		payloadOff = p.Off
	} else if _, off, ok := findBootSpec(base); ok {
		payloadOff = off
	} else {
		return nil, 0, "", err
	}
	if !hasFDT(base[:payloadOff]) {
		return nil, 0, "", errors.New("no device tree before the kernel payload; m1n1 would have nothing to pass godeep")
	}
	kept := stripTrailingBootargs(base[:payloadOff])
	note := describeLogo(base, payloadOff)
	if len(logo) > 0 {
		end, ok := m1n1End(base, payloadOff)
		if ok {
			rest := kept[end:]
			if hasLogo(kept, end) {
				rest = kept[end+logoSize:]
			}
			kept = append(append(append([]byte{}, kept[:end]...), logo...), rest...)
			note = "logo: custom payload"
		} else {
			note = "logo: left out (this m1n1 has no AURALOAD header to say where its payloads start)"
		}
	}
	var out bytes.Buffer
	out.Write(kept)
	if bootargs != "" {
		out.WriteString("chosen.bootargs=" + bootargs + "\n")
	}
	return out.Bytes(), payloadOff, note, nil
}

// stripTrailingBootargs removes an immediately trailing "chosen.bootargs=...\n"
// line so rebasing an existing boot.bin replaces its bootargs rather than stacking.
func stripTrailingBootargs(b []byte) []byte {
	const prefix = "chosen.bootargs="
	for bytes.HasSuffix(b, []byte("\n")) {
		idx := bytes.LastIndex(b[:len(b)-1], []byte(prefix))
		if idx >= 0 && bytes.IndexByte(b[idx:len(b)-1], '\n') < 0 {
			b = b[:idx]
			continue
		}
		break
	}
	return b
}

// build returns base with its kernel payload replaced by gzip(kernel),
// preceded by a "chosen.bootargs=ARGS" line if bootargs is set (m1n1 sets
// /chosen properties from chosen.NAME=VALUE lines among its payloads).
// A non-empty logo (a custom logo payload) goes right after m1n1, replacing
// one already there. It also returns how many bytes of base (m1n1 and its
// other payloads) it kept and a note on the logo.
func build(base, kernel []byte, bootargs string, logo []byte) ([]byte, int, string, error) {
	if !isImage(kernel) {
		return nil, 0, "", errors.New("kernel is not an arm64 Image (build it with make image BOARD=applem1)")
	}
	head, kept, note, err := prefix(base, bootargs, logo)
	if err != nil {
		return nil, 0, "", err
	}
	out := bytes.NewBuffer(head)
	zw, _ := gzip.NewWriterLevel(out, gzip.BestCompression)
	if _, err := zw.Write(kernel); err != nil {
		return nil, 0, "", err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, "", err
	}
	return out.Bytes(), kept, note, nil
}

// BuildBoot produces a storage-chainloading m1n1 boot.bin (boot=SPEC, no
// embedded kernel) from base (either a kernel-bearing boot.bin or an existing
// boot= loader binary).
func BuildBoot(base []byte, spec, bootargs string, logo []byte) ([]byte, int, string, error) {
	return buildBoot(base, spec, bootargs, logo)
}

// FindBootSpec returns the boot=SPEC payload line and its offset in an
// existing storage-chainloading boot.bin.
func FindBootSpec(data []byte) (spec string, off int, ok bool) {
	return findBootSpec(data)
}

// PartUUIDFromSpec extracts the GPT partition UUID from a boot=SPEC string.
func PartUUIDFromSpec(spec string) string {
	i := strings.IndexByte(spec, ';')
	if i <= 0 {
		return ""
	}
	u := spec[:i]
	if !isUUID(u) {
		return ""
	}
	return u
}

// buildBoot is build without a kernel: a "boot=SPEC" line after the other
// payloads, then the end marker (4 zero bytes). m1n1 loads the kernel and
// device tree SPEC names from the internal SSD (aurora's boot_storage.c);
// if it can't, it waits for a host on USB (its proxy) instead of booting.
func buildBoot(base []byte, spec, bootargs string, logo []byte) ([]byte, int, string, error) {
	if err := checkBootSpec(spec); err != nil {
		return nil, 0, "", err
	}
	head, kept, note, err := prefix(base, bootargs, logo)
	if err != nil {
		return nil, 0, "", err
	}
	out := append(head, "boot="+spec+"\n"...)
	return append(out, 0, 0, 0, 0), kept, note, nil
}

// checkBootSpec checks SPEC as aurora's boot_storage_load and
// rust_load_image do: a partition UUID, the Image and the device tree as
// FAT paths, and "-" (no initramfs) or a third path.
func checkBootSpec(spec string) error {
	f := strings.Split(spec, ";")
	if len(f) != 4 {
		return fmt.Errorf("boot=%s: want PARTUUID;IMAGE;DTB;- (4 fields, got %d)", spec, len(f))
	}
	if !isUUID(f[0]) {
		return fmt.Errorf("boot=%s: %q is not a partition UUID", spec, f[0])
	}
	for i, path := range f[1:] {
		if i == 2 && path == "-" {
			continue
		}
		if path == "-" || !validFATPath(path) { // "-" means "none" only for the initramfs
			return fmt.Errorf("boot=%s: %q is not a path m1n1 accepts (printable ASCII, no \\ ; . .. or empty parts)", spec, path)
		}
	}
	return nil
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}

// validFATPath is aurora's valid_fat_path (rust/src/chainload.rs).
func validFATPath(path string) bool {
	if path == "" {
		return false
	}
	for i := 0; i < len(path); i++ {
		if c := path[i]; c < 0x20 || c >= 0x7f || c == ';' || c == '\\' {
			return false
		}
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// findBootSpec finds a "boot=" line among a boot.bin's payloads (one
// buildBoot wrote: it follows the last device tree), and where m1n1's
// payloads before it end.
func findBootSpec(data []byte) (string, int, bool) {
	j := bytes.LastIndex(data, []byte("boot="))
	if j < 0 {
		return "", 0, false
	}
	end := bytes.IndexByte(data[j:], '\n')
	if end < 0 || !allZero(data[j+end+1:]) {
		return "", 0, false
	}
	spec := string(data[j+len("boot=") : j+end])
	if checkBootSpec(spec) != nil {
		return "", 0, false
	}
	return spec, j, true
}

// findDTB returns the device tree among b's payloads whose root is
// compatible with compat (what m1n1 matches against the machine's
// target-type), e.g. apple,j316s.
func findDTB(b []byte, compat string) ([]byte, error) {
	var seen int
	for i := 0; i+40 <= len(b); i++ {
		if binary.BigEndian.Uint32(b[i:]) != 0xd00dfeed {
			continue
		}
		size := int(binary.BigEndian.Uint32(b[i+4:]))
		if size < 40 || size > len(b)-i {
			continue
		}
		root, err := fdt.Parse(b[i : i+size])
		if err != nil {
			continue
		}
		seen++
		if root.Compatible(compat) {
			return append([]byte{}, b[i:i+size]...), nil
		}
		i += size - 1
	}
	return nil, fmt.Errorf("no device tree for %s among %d in the base", compat, seen)
}

// hasFDT reports whether b contains a plausible flattened device tree header.
func hasFDT(b []byte) bool {
	for i := 0; i+40 <= len(b); i++ {
		if binary.BigEndian.Uint32(b[i:]) != 0xd00dfeed {
			continue
		}
		size := binary.BigEndian.Uint32(b[i+4:])
		if size >= 40 && int(size) <= len(b)-i && binary.BigEndian.Uint32(b[i+20:]) >= 16 {
			return true
		}
	}
	return false
}
