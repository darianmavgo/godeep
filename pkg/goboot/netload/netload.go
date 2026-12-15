// Package netload is GoBoot's network image receive protocol: a destation
// builds a GoDeep Image, pushes it over TCP into GoDeep boot slot 1 or 2
// (BOOTGODEEP1 / BOOTGODEEP2), and optionally selects that slot for the next
// boot. Transport is plain TCP (LAN or Tailscale); USB-C serial is not required.
//
// Wire format (little-endian):
//
//	magic uint32 = "GBNL" (0x4c4e4247)
//	version uint16 = 1
//	cmd uint16
//	flags uint32
//	body_len uint32
//	body[body_len]
//	sha256(body) [32]   — omitted when body_len == 0
//
// Replies use the same header with cmd = CmdReply, body = status uint32 + message.
package netload

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"godeep/pkg/goboot/netslot"
	"godeep/pkg/gooutside"
)

const (
	Magic   = 0x4c4e4247 // "GBNL" LE
	Version = 1

	CmdHello  = 1
	CmdPut    = 2
	CmdSelect = 3
	CmdStatus = 4
	CmdBoot   = 5
	CmdReply  = 0xffff

	FlagSelectAfter = 1 << 0 // with CmdPut: also mark the slot active
	FlagBootAfter   = 1 << 1 // with CmdPut/CmdSelect: request reboot after

	StatusOK      = 0
	StatusBadReq  = 1
	StatusBadSlot = 2
	StatusBadImg  = 3
	StatusIO      = 4
	StatusBusy    = 5

	MaxImage = 256 << 20 // 256 MiB compressed Image.gz ceiling
	hdrSize  = 16
)

// Header is a decoded frame header.
type Header struct {
	Magic   uint32
	Version uint16
	Cmd     uint16
	Flags   uint32
	BodyLen uint32
}

// EncodeHeader writes a 16-byte header.
func EncodeHeader(h Header) []byte {
	b := make([]byte, hdrSize)
	le := binary.LittleEndian
	le.PutUint32(b[0:], h.Magic)
	le.PutUint16(b[4:], h.Version)
	le.PutUint16(b[6:], h.Cmd)
	le.PutUint32(b[8:], h.Flags)
	le.PutUint32(b[12:], h.BodyLen)
	return b
}

// DecodeHeader reads a 16-byte header.
func DecodeHeader(b []byte) (Header, error) {
	if len(b) < hdrSize {
		return Header{}, io.ErrUnexpectedEOF
	}
	le := binary.LittleEndian
	h := Header{
		Magic:   le.Uint32(b[0:]),
		Version: le.Uint16(b[4:]),
		Cmd:     le.Uint16(b[6:]),
		Flags:   le.Uint32(b[8:]),
		BodyLen: le.Uint32(b[12:]),
	}
	if h.Magic != Magic {
		return h, fmt.Errorf("netload: bad magic %#x", h.Magic)
	}
	if h.Version != Version {
		return h, fmt.Errorf("netload: unsupported version %d", h.Version)
	}
	return h, nil
}

// PutBody is the CmdPut payload before the image bytes.
//
//	slot[16] null-padded ASCII
//	raw_size uint64     — uncompressed Image size (0 if unknown)
//	gz_size uint64      — len(image)
//	built_unix uint64   — seconds since epoch
//	from[32] null-padded hostname
//	then gz_size bytes of Image.gz
type PutBody struct {
	Slot     netslot.Slot
	RawSize  uint64
	GzSize   uint64
	Built    time.Time
	From     string
	Image    []byte
}

const putMetaSize = 16 + 8 + 8 + 8 + 32

// EncodePutBody builds the CmdPut body (meta + image).
func EncodePutBody(p PutBody) []byte {
	b := make([]byte, putMetaSize, putMetaSize+len(p.Image))
	copy(b[:16], p.Slot)
	le := binary.LittleEndian
	le.PutUint64(b[16:], p.RawSize)
	le.PutUint64(b[24:], p.GzSize)
	if !p.Built.IsZero() {
		le.PutUint64(b[32:], uint64(p.Built.Unix()))
	}
	copy(b[40:72], p.From)
	return append(b, p.Image...)
}

// DecodePutBody parses a CmdPut body.
func DecodePutBody(b []byte) (PutBody, error) {
	if len(b) < putMetaSize {
		return PutBody{}, errors.New("netload: put body too short")
	}
	le := binary.LittleEndian
	slotName := cstring(b[:16])
	slot, ok := netslot.Parse(slotName)
	if !ok {
		return PutBody{}, fmt.Errorf("netload: bad slot %q", slotName)
	}
	p := PutBody{
		Slot:    slot,
		RawSize: le.Uint64(b[16:]),
		GzSize:  le.Uint64(b[24:]),
		From:    cstring(b[40:72]),
	}
	if u := le.Uint64(b[32:]); u != 0 {
		p.Built = time.Unix(int64(u), 0).UTC()
	}
	img := b[putMetaSize:]
	if p.GzSize != 0 && uint64(len(img)) != p.GzSize {
		return PutBody{}, fmt.Errorf("netload: gz size %d != body %d", p.GzSize, len(img))
	}
	if p.GzSize == 0 {
		p.GzSize = uint64(len(img))
	}
	p.Image = img
	if len(p.Image) > MaxImage {
		return PutBody{}, fmt.Errorf("netload: image %d exceeds %d", len(p.Image), MaxImage)
	}
	return p, nil
}

func cstring(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// EncodeSelectBody is a 16-byte null-padded slot name.
func EncodeSelectBody(s netslot.Slot) []byte {
	b := make([]byte, 16)
	copy(b, s)
	return b
}

// DecodeSelectBody parses CmdSelect.
func DecodeSelectBody(b []byte) (netslot.Slot, error) {
	if len(b) < 1 {
		return "", errors.New("netload: empty select")
	}
	name := cstring(b)
	if len(b) >= 16 {
		name = cstring(b[:16])
	}
	s, ok := netslot.Parse(name)
	if !ok {
		return "", fmt.Errorf("netload: bad slot %q", name)
	}
	return s, nil
}

// Reply is a CmdReply body: status uint32 + UTF-8 message.
type Reply struct {
	Status  uint32
	Message string
}

func EncodeReply(r Reply) []byte {
	b := make([]byte, 4, 4+len(r.Message))
	binary.LittleEndian.PutUint32(b, r.Status)
	return append(b, r.Message...)
}

func DecodeReply(b []byte) (Reply, error) {
	if len(b) < 4 {
		return Reply{}, errors.New("netload: short reply")
	}
	return Reply{Status: binary.LittleEndian.Uint32(b[:4]), Message: string(b[4:])}, nil
}

// SlotInfo is one slot's status snapshot.
type SlotInfo struct {
	Slot   netslot.Slot
	Bytes  int
	SHA256 [32]byte
	Info   string
	Present bool
}

// Status is the server's CmdStatus payload (text, UTF-8).
type Status struct {
	Active netslot.Slot
	Slots  []SlotInfo
	Listen string
}

// FormatStatus encodes Status as a stable text body for CmdStatus replies.
func FormatStatus(st Status) string {
	var b []byte
	b = append(b, fmt.Sprintf("active=%s\n", st.Active)...)
	if st.Listen != "" {
		b = append(b, fmt.Sprintf("listen=%s\n", st.Listen)...)
	}
	for _, s := range st.Slots {
		label := netslot.Label(s.Slot)
		if !s.Present {
			b = append(b, fmt.Sprintf("slot=%s label=%s present=0\n", s.Slot, label)...)
			continue
		}
		b = append(b, fmt.Sprintf("slot=%s label=%s present=1 bytes=%d sha256=%x\n", s.Slot, label, s.Bytes, s.SHA256)...)
		if s.Info != "" {
			for _, line := range splitLines(s.Info) {
				b = append(b, fmt.Sprintf("  %s\n", line)...)
			}
		}
	}
	return string(b)
}

// ActiveFromStatus reads the active= line from a FormatStatus body.
// An empty active defaults to slot 1.
func ActiveFromStatus(text string) netslot.Slot {
	for _, line := range splitLines(text) {
		if v, ok := strings.CutPrefix(line, "active="); ok {
			if s, ok := netslot.Parse(v); ok {
				return s
			}
		}
	}
	return netslot.Slot1
}

// InactiveSlot is the slot that is not active (default push target).
func InactiveSlot(active netslot.Slot) netslot.Slot {
	if active == "" {
		active = netslot.Slot1
	}
	return netslot.Other(active)
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// Store is what the netload server writes to (SSD FAT, or a host test map).
type Store interface {
	WriteSlot(slot netslot.Slot, image []byte, info string) error
	Select(slot netslot.Slot) error
	Status() (Status, error)
}

// Booter optionally reboots after a successful put/select with FlagBootAfter.
type Booter interface {
	Boot() error
}

// PrepareImage gzip-compresses an arm64 Image if needed and returns the
// Image.gz bytes plus uncompressed size. Reuses gooutside's Image checks.
func PrepareImage(img []byte) (gz []byte, raw int, err error) {
	return gooutside.GzipImage(img)
}

// InfoText builds the info.txt written beside Image.gz.
func InfoText(slot netslot.Slot, raw, gz int, sum [32]byte, built time.Time, from string) string {
	when := built.UTC().Format("2006-01-02 15:04:05")
	if built.IsZero() {
		when = time.Now().UTC().Format("2006-01-02 15:04:05")
	}
	if from == "" {
		from = "unknown"
	}
	return fmt.Sprintf("slot: %s\npartition: %s\nbuilt: %s\nrev: pushed from %s at %s\nimage: %d bytes, Image.gz %d bytes, sha256 %x\n",
		slot, netslot.Label(slot), when, from, time.Now().UTC().Format("2006-01-02 15:04:05"), raw, gz, sum)
}

// WriteFrame writes one framed message.
func WriteFrame(w io.Writer, cmd uint16, flags uint32, body []byte) error {
	h := Header{Magic: Magic, Version: Version, Cmd: cmd, Flags: flags, BodyLen: uint32(len(body))}
	if _, err := w.Write(EncodeHeader(h)); err != nil {
		return err
	}
	if len(body) == 0 {
		return nil
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	_, err := w.Write(sum[:])
	return err
}

// ReadFrame reads one framed message.
func ReadFrame(r io.Reader) (Header, []byte, error) {
	var hdr [hdrSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Header{}, nil, err
	}
	h, err := DecodeHeader(hdr[:])
	if err != nil {
		return h, nil, err
	}
	if h.BodyLen > MaxImage+putMetaSize+1024 {
		return h, nil, fmt.Errorf("netload: body %d too large", h.BodyLen)
	}
	if h.BodyLen == 0 {
		return h, nil, nil
	}
	body := make([]byte, h.BodyLen)
	if _, err := io.ReadFull(r, body); err != nil {
		return h, nil, err
	}
	var want [32]byte
	if _, err := io.ReadFull(r, want[:]); err != nil {
		return h, nil, err
	}
	got := sha256.Sum256(body)
	if got != want {
		return h, nil, errors.New("netload: body checksum mismatch")
	}
	return h, body, nil
}
