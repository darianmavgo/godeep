// Package payload walks the payloads after a GoBoot or m1n1 image (m1n1
// src/payload.c load_one_payload): gzip streams (unpacked and walked in
// turn), device trees, an ARM64 Image, cpio or m1n1 initramfs, signatures,
// the custom logo and config lines (key=value\n), until 4 zero bytes or an
// IMG4 (SEP firmware after m1n1). It is pure: it never touches hardware, so
// tools/goboot reads boot.bin files with the same code GoBoot boots from.
package payload

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	gzMagic        = []byte{0x1f, 0x8b}
	xzMagic        = []byte{0xfd, '7', 'z', 'X', 'Z', 0}
	zimgMagic      = []byte("zimg") // Linux EFI zboot at offset 4 (MZ at 0)
	fdtMagic       = []byte{0xd0, 0x0d, 0xfe, 0xed}
	kernelMagic    = []byte{'A', 'R', 'M', 0x64} // at 0x38
	cpioMagic      = []byte("07070")
	img4Magic      = []byte{0x16, 0x04, 'I', 'M', 'G', '4'} // at 5
	sigMagic       = []byte("m1n1_sig")
	initramfsMagic = []byte("m1n1_initramfs")
	logoMagic      = []byte("m1n1_logo_256128")
)

const (
	logoSize   = 4 * (256*256 + 128*128)
	maxVarName = 64
	maxVarSize = 1024
	maxChosen  = 16
	// MaxUnpacked bounds one gzip payload (m1n1: 1 GB; GoBoot's RAM is
	// 768 MB, and godeep's uncompressed Image is ~96 MB).
	MaxUnpacked = 256 << 20
)

// Var is one config line.
type Var struct{ Key, Value string }

// DTB is a device tree payload.
type DTB struct {
	Off        int // in the buffer it was found in
	Data       []byte
	Compatible []string
}

// Set is everything the walk found, in order.
type Set struct {
	Logo       []byte // the custom logo payload, magic included
	DTBs       []DTB
	Kernel     []byte // an ARM64 Image (in-line or unpacked)
	KernelSize uint64 // image_size from its header (bytes it needs, with BSS)
	Initrd     []byte
	Vars       []Var
	Chosen     []Var // chosen.* lines, as given (at most 16)
	Chainload  string
	Boot       string // the first boot= line wins
	ConfigLost bool   // a line was lost here or by an earlier stage
	End        int    // where the walk stopped in the top buffer
	Notes      []string
}

// Walk reads every payload from the start of b.
func Walk(b []byte) (*Set, error) {
	s := &Set{}
	end, err := s.walk(b, true)
	s.End = end
	return s, err
}

func (s *Set) note(f string, a ...any) { s.Notes = append(s.Notes, fmt.Sprintf(f, a...)) }

func (s *Set) walk(b []byte, top bool) (int, error) {
	p := 0
	for p < len(b) {
		n, err := s.one(b[p:], top)
		if err != nil {
			return p, err
		}
		if n <= 0 {
			return p, nil
		}
		p += n
	}
	return p, nil
}

// one reads the payload at the start of b: how many bytes it took, 0 at
// the end.
func (s *Set) one(b []byte, top bool) (int, error) {
	at := func(off int, m []byte) bool { return len(b) >= off+len(m) && bytes.Equal(b[off:off+len(m)], m) }
	switch {
	case at(0, gzMagic):
		return s.gunzip(b)
	case at(0, xzMagic):
		return 0, errors.New("payload: xz payloads aren't supported by GoBoot yet (use gzip: m1n1boot writes gzip)")
	case at(0, []byte{'M', 'Z'}) && at(4, zimgMagic):
		return s.zboot(b)
	case at(0, fdtMagic):
		if len(b) < 8 {
			return 0, errors.New("payload: short device tree")
		}
		size := int(binary.BigEndian.Uint32(b[4:]))
		if size < 40 || size > len(b) {
			return 0, fmt.Errorf("payload: device tree of %d bytes in %d", size, len(b))
		}
		d := DTB{Data: b[:size], Compatible: rootCompatible(b[:size])}
		s.DTBs = append(s.DTBs, d)
		return size, nil
	case at(0, cpioMagic):
		if top {
			return 0, errors.New("payload: uncompressed cpio archives aren't supported (as m1n1)")
		}
		s.Initrd = b
		return len(b), nil
	case at(0x38, kernelMagic):
		if len(b) < 64 {
			return 0, errors.New("payload: short kernel")
		}
		s.KernelSize = binary.LittleEndian.Uint64(b[16:])
		if s.KernelSize == 0 || s.KernelSize > MaxUnpacked {
			return 0, fmt.Errorf("payload: kernel image_size %#x", s.KernelSize)
		}
		if top {
			// In-line: Image has no file size, so this is the last payload.
			s.Kernel = b[:min(uint64(len(b)), s.KernelSize)]
			return 0, nil
		}
		s.Kernel = b
		return len(b), nil
	case at(0, sigMagic):
		if len(b) < 12 {
			return 0, errors.New("payload: short signature")
		}
		n := int(binary.LittleEndian.Uint32(b[8:]))
		if n < 12 || n > len(b) {
			return 0, fmt.Errorf("payload: signature of %d bytes", n)
		}
		return n, nil
	case at(0, initramfsMagic):
		h := len(initramfsMagic) + 4
		if len(b) < h {
			return 0, errors.New("payload: short initramfs header")
		}
		n := int(binary.LittleEndian.Uint32(b[len(initramfsMagic):]))
		if n > len(b)-h {
			return 0, fmt.Errorf("payload: initramfs of %d bytes in %d", n, len(b)-h)
		}
		s.Initrd = b[h : h+n]
		return h + n, nil
	case at(0, logoMagic):
		n := len(logoMagic) + logoSize
		if len(b) < n {
			return 0, errors.New("payload: short logo")
		}
		s.Logo = b[:n]
		return n, nil
	case len(b) < 4 || at(0, []byte{0, 0, 0, 0}) || at(5, img4Magic):
		return 0, nil
	}
	return s.line(b)
}

func (s *Set) gunzip(b []byte) (int, error) {
	r := bytes.NewReader(b)
	z, err := gzip.NewReader(r)
	if err != nil {
		return 0, fmt.Errorf("payload: gzip: %v", err)
	}
	z.Multistream(false)
	out, err := readChunked(z, MaxUnpacked)
	if err != nil {
		return 0, fmt.Errorf("payload: gzip: %v", err)
	}
	used := len(b) - r.Len()
	s.note("gzip: %d bytes unpacked to %d", used, len(out))
	if _, err := s.walk(out, false); err != nil {
		return 0, err
	}
	return used, nil
}

// zboot unpacks a Linux EFI zboot ("zimg") ARM64 kernel container.
func (s *Set) zboot(b []byte) (int, error) {
	if len(b) < 0x38 {
		return 0, errors.New("payload: short EFI zboot header")
	}
	off := int(binary.LittleEndian.Uint32(b[8:]))
	size := int(binary.LittleEndian.Uint32(b[12:]))
	comp := strings.TrimRight(string(b[0x18:0x38]), "\x00")
	if off < 0x38 || size <= 0 || off+size > len(b) {
		return 0, fmt.Errorf("payload: EFI zboot payload %#x+%#x out of bounds (%#x)", off, size, len(b))
	}
	s.note("zboot: %s payload %d bytes at %#x", comp, size, off)
	if _, err := s.walk(b[off:off+size], false); err != nil {
		return 0, err
	}
	return len(b), nil
}

// readChunked reads r up to limit bytes without io.ReadAll's repeated
// growslice reallocations (which fragment GoBoot's bare-metal heap arenas
// when unpacking a ~100 MB kernel).
func readChunked(r io.Reader, limit int) ([]byte, error) {
	const (
		firstChunk = 64 << 10
		nextChunk  = 4 << 20
	)
	var (
		chunks [][]byte
		total  int
	)
	for {
		sz := nextChunk
		if len(chunks) == 0 {
			sz = firstChunk
		}
		// Allow reading 1 byte past limit so we detect overflow without
		// allocating a full extra chunk.
		if rem := limit + 1 - total; sz > rem {
			sz = rem
		}
		buf := make([]byte, sz)
		filled := 0
		var err error
		for filled < len(buf) {
			var n int
			n, err = r.Read(buf[filled:])
			filled += n
			if err != nil {
				break
			}
		}
		if filled > 0 {
			total += filled
			if total > limit {
				return nil, fmt.Errorf("stream unpacks past %d MB", limit>>20)
			}
			chunks = append(chunks, buf[:filled])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(chunks) == 0 {
		return nil, nil
	}
	if len(chunks) == 1 {
		return chunks[0], nil
	}
	out := make([]byte, total)
	off := 0
	for i, c := range chunks {
		off += copy(out[off:], c)
		chunks[i] = nil
	}
	return out, nil
}

// line is check_var: a key=value line, or a config line lost to damage.
func (s *Set) line(b []byte) (int, error) {
	lim := min(len(b), maxVarName+1)
	eq := bytes.IndexByte(b[:lim], '=')
	nl := bytes.IndexByte(b, '\n')
	if eq <= 0 || bytes.IndexByte(b[:eq], 0) >= 0 {
		if nl < 0 {
			return 0, nil // not a line: the end, as m1n1 when it can't read on
		}
		s.ConfigLost = true
		s.note("unreadable config line %q", trunc(b[:nl]))
		return nl + 1, nil
	}
	if k := bytes.IndexByte(b[:eq], '\n'); k >= 0 {
		// A line without '=' ran into this one.
		s.ConfigLost = true
		return k + 1, nil
	}
	vl := min(len(b)-eq-1, maxVarSize+1)
	e := bytes.IndexByte(b[eq+1:eq+1+vl], '\n')
	if e < 0 {
		s.ConfigLost = true
		return 0, nil
	}
	v := Var{string(b[:eq]), string(b[eq+1 : eq+1+e])}
	s.Vars = append(s.Vars, v)
	switch {
	case strings.HasPrefix(v.Key, "chosen."):
		if len(s.Chosen) >= maxChosen {
			s.ConfigLost = true
		} else {
			s.Chosen = append(s.Chosen, v)
		}
	case v.Key == "m1n1.config-lost":
		s.ConfigLost = true
	case v.Key == "chainload":
		s.Chainload = v.Value
	case v.Key == "boot":
		if s.Boot == "" {
			s.Boot = v.Value
		}
	}
	return eq + 1 + e + 1, nil
}

func trunc(b []byte) string {
	if len(b) > 40 {
		return string(b[:40]) + "..."
	}
	return string(b)
}

// FindDTB is the device tree for compat ("apple,j316s"): the last match,
// as m1n1 keeps the last of equal rank.
func (s *Set) FindDTB(compat string) (DTB, bool) {
	var best DTB
	ok := false
	for _, d := range s.DTBs {
		for _, c := range d.Compatible {
			if c == compat {
				best, ok = d, true
			}
		}
	}
	return best, ok
}

// rootCompatible reads the root node's "compatible" from a flattened tree
// (structure block walk, no library: just enough for payload matching).
func rootCompatible(b []byte) []string {
	be := binary.BigEndian
	if len(b) < 40 {
		return nil
	}
	offStruct, offStr := int(be.Uint32(b[8:])), int(be.Uint32(b[12:]))
	if offStruct >= len(b) || offStr >= len(b) {
		return nil
	}
	p, depth := offStruct, 0
	for p+4 <= len(b) {
		tok := be.Uint32(b[p:])
		p += 4
		switch tok {
		case 1: // BEGIN_NODE
			e := bytes.IndexByte(b[p:], 0)
			if e < 0 {
				return nil
			}
			p += (e + 4) &^ 3
			depth++
		case 2: // END_NODE
			depth--
			if depth <= 0 {
				return nil
			}
		case 3: // PROP
			if p+8 > len(b) {
				return nil
			}
			ln, nameOff := int(be.Uint32(b[p:])), int(be.Uint32(b[p+4:]))
			p += 8
			if ln < 0 || p+ln > len(b) {
				return nil
			}
			val := b[p : p+ln]
			p += (ln + 3) &^ 3
			if depth != 1 || offStr+nameOff >= len(b) {
				continue
			}
			name := b[offStr+nameOff:]
			if e := bytes.IndexByte(name, 0); e >= 0 && string(name[:e]) == "compatible" {
				var out []string
				for _, c := range bytes.Split(bytes.TrimRight(val, "\x00"), []byte{0}) {
					out = append(out, string(c))
				}
				return out
			}
		case 4: // NOP
		default:
			return nil
		}
	}
	return nil
}

// Spec is a boot= line: PARTUUID;IMAGE;DTB|-;INITRD|-.
// When DTB is "-", Spec.DTB is "" and GoBoot uses its compiled-in DTB.
type Spec struct {
	PartUUID, Image, DTB, Initrd string
}

// ParseBoot checks a boot= value as aurora's boot_storage_load does,
// also allowing "-" for DTB so GoBoot can use its compiled-in device tree.
func ParseBoot(v string) (Spec, error) {
	f := strings.Split(v, ";")
	if len(f) != 4 {
		return Spec{}, fmt.Errorf("boot=%s: want PARTUUID;IMAGE;DTB|-;INITRD|- (4 fields, got %d)", v, len(f))
	}
	if !IsUUID(f[0]) {
		return Spec{}, fmt.Errorf("boot=%s: %q is not a partition UUID", v, f[0])
	}
	for i, p := range f[1:] {
		if (i == 1 || i == 2) && p == "-" {
			continue
		}
		if !ValidFATPath(p) {
			return Spec{}, fmt.Errorf("boot=%s: %q is not a valid path", v, p)
		}
	}
	s := Spec{f[0], f[1], f[2], f[3]}
	if s.DTB == "-" {
		s.DTB = ""
	}
	if s.Initrd == "-" {
		s.Initrd = ""
	}
	return s, nil
}

// Chain is a chainload= line: PARTUUID;PATH.
type Chain struct{ PartUUID, Path string }

// ParseChainload checks a chainload= value (rust/src/chainload.rs).
func ParseChainload(v string) (Chain, error) {
	u, p, ok := strings.Cut(v, ";")
	if !ok || !IsUUID(u) || !ValidFATPath(p) {
		return Chain{}, fmt.Errorf("chainload=%s: want PARTUUID;PATH", v)
	}
	return Chain{u, p}, nil
}

// IsUUID is a 36-character GUID in either case.
func IsUUID(s string) bool {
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

// ValidFATPath is aurora's valid_fat_path: printable ASCII, no ; or \,
// no empty, . or .. parts.
func ValidFATPath(path string) bool {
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
