// Package pack assembles self-contained GoBoot stage-2 boot.bin images
// directly from a bare GoBoot raw image (make goboot) without m1n1 or
// tools/m1n1boot.
package pack

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"godeep/kernel/fdt"
	"godeep/pkg/goboot/display"
	"godeep/pkg/goboot/image"
	"godeep/pkg/goboot/payload"
)

const armImageMagic = 0x644d5241 // "ARM\x64" at offset 0x38 of an arm64 Image

// Options configures the payloads appended after a bare GoBoot raw image.
type Options struct {
	Logo     []byte // optional custom logo payload (m1n1_logo_256128 format); empty uses GoBoot's built-in logo
	DTB      []byte // optional explicit FDT payload; empty uses GoBoot's built-in DTB
	BootArgs string // optional single-line /chosen/bootargs value
	BootSpec string // storage boot= spec (PARTUUID;IMAGE;DTB|-;INITRD|-); mutually exclusive with Kernel
	Kernel   []byte // uncompressed arm64 Image (gzipped into payload); mutually exclusive with BootSpec
}

// Pack appends payloads to a bare GoBoot raw image (as written by make goboot)
// and verifies the result with image.Parse and payload.Walk.
func Pack(goboot []byte, opt Options) ([]byte, error) {
	in, err := image.Parse(goboot)
	if err != nil {
		return nil, fmt.Errorf("pack: goboot: %w", err)
	}
	if !in.GoBoot {
		return nil, errors.New("pack: loader is not a GoBoot image (missing GOBOOT block)")
	}
	if uint64(len(goboot)) != in.Footprint {
		return nil, fmt.Errorf("pack: goboot image is %d bytes, footprint %#x (already carries payloads; pass bare goboot.bin or use Repack)", len(goboot), in.Footprint)
	}
	return build(goboot, opt)
}

// Repack replaces the payloads on an existing GoBoot image while keeping its
// bare GoBoot loader bytes intact.
func Repack(existing []byte, opt Options) ([]byte, error) {
	in, err := image.Parse(existing)
	if err != nil {
		return nil, fmt.Errorf("repack: %w", err)
	}
	if !in.GoBoot {
		return nil, errors.New("repack: existing loader is not a GoBoot image (missing GOBOOT block)")
	}
	return build(existing[:in.Footprint], opt)
}

func build(bare []byte, opt Options) ([]byte, error) {
	hasBoot := opt.BootSpec != ""
	hasKernel := len(opt.Kernel) > 0
	if hasBoot == hasKernel {
		return nil, errors.New("pack: set exactly one of BootSpec or Kernel")
	}
	if strings.ContainsAny(opt.BootArgs, "\n\r\x00") {
		return nil, errors.New("pack: bootargs must be a single line without NUL")
	}
	if len(opt.Logo) > 0 {
		if _, err := display.ParseLogo(opt.Logo); err != nil {
			return nil, fmt.Errorf("pack: logo: %w", err)
		}
		if len(opt.Logo) != display.LogoSize {
			return nil, fmt.Errorf("pack: logo is %d bytes, want %d", len(opt.Logo), display.LogoSize)
		}
	}
	if len(opt.DTB) > 0 {
		if _, err := fdt.Parse(opt.DTB); err != nil {
			return nil, fmt.Errorf("pack: dtb: %w", err)
		}
	}
	if hasBoot {
		if _, err := payload.ParseBoot(opt.BootSpec); err != nil {
			return nil, fmt.Errorf("pack: %w", err)
		}
	}
	if hasKernel {
		if len(opt.Kernel) < 64 || binary.LittleEndian.Uint32(opt.Kernel[0x38:]) != armImageMagic {
			return nil, errors.New("pack: kernel is not an arm64 Image (missing ARM\\x64 magic)")
		}
	}

	var out bytes.Buffer
	out.Grow(len(bare) + len(opt.Logo) + len(opt.DTB) + 256)
	out.Write(bare)
	if len(opt.Logo) > 0 {
		out.Write(opt.Logo)
	}
	if len(opt.DTB) > 0 {
		out.Write(opt.DTB)
	}
	if opt.BootArgs != "" {
		out.WriteString("chosen.bootargs=" + opt.BootArgs + "\n")
	}
	if hasBoot {
		out.WriteString("boot=" + opt.BootSpec + "\n")
	} else {
		zw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
		if err != nil {
			return nil, err
		}
		if _, err := zw.Write(opt.Kernel); err != nil {
			return nil, err
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
	}
	out.Write([]byte{0, 0, 0, 0})

	res := out.Bytes()
	in, err := image.Parse(res)
	if err != nil {
		return nil, fmt.Errorf("pack: verify header: %w", err)
	}
	set, err := payload.Walk(in.Payloads(res))
	if err != nil {
		return nil, fmt.Errorf("pack: verify payloads: %w", err)
	}
	if set.ConfigLost {
		return nil, errors.New("pack: verify payloads: config line lost")
	}
	if hasBoot && set.Boot != opt.BootSpec {
		return nil, fmt.Errorf("pack: verify payloads: boot=%q, want %q", set.Boot, opt.BootSpec)
	}
	if hasKernel && len(set.Kernel) != len(opt.Kernel) {
		return nil, fmt.Errorf("pack: verify payloads: unpacked kernel %d bytes, want %d", len(set.Kernel), len(opt.Kernel))
	}
	return res, nil
}

// Info is the parsed header and payloads of a boot.bin image.
type Info struct {
	Image    *image.Info
	Payloads *payload.Set
	BootArgs string
}

// Inspect parses a GoBoot (or AURALOAD) boot.bin image and its payloads.
func Inspect(b []byte) (*Info, error) {
	im, err := image.Parse(b)
	if err != nil {
		return nil, err
	}
	var set *payload.Set
	if p := im.Payloads(b); len(p) > 0 {
		set, err = payload.Walk(p)
		if err != nil {
			return nil, err
		}
	} else {
		set = &payload.Set{}
	}
	var bootargs string
	for _, c := range set.Chosen {
		if c.Key == "chosen.bootargs" {
			bootargs = c.Value
		}
	}
	return &Info{Image: im, Payloads: set, BootArgs: bootargs}, nil
}

// FindBootSpec returns the boot= spec and chosen.bootargs from a boot.bin image.
func FindBootSpec(b []byte) (spec, bootargs string, ok bool) {
	info, err := Inspect(b)
	if err != nil || info.Payloads.Boot == "" {
		return "", "", false
	}
	return info.Payloads.Boot, info.BootArgs, true
}

// HasKernel reports whether b is a valid boot.bin with an embedded kernel Image.
func HasKernel(b []byte) bool {
	info, err := Inspect(b)
	return err == nil && len(info.Payloads.Kernel) > 0
}

// PartUUIDFromSpec extracts the GPT partition UUID from a boot= spec.
func PartUUIDFromSpec(spec string) string {
	s, err := payload.ParseBoot(spec)
	if err != nil {
		return ""
	}
	return s.PartUUID
}

// ShortSummary returns a one-line summary of a boot.bin for slot listings.
func ShortSummary(b []byte) (string, error) {
	info, err := Inspect(b)
	if err != nil {
		return "", err
	}
	kind := "m1n1"
	if info.Image.GoBoot {
		kind = "GoBoot"
	}
	logoNote := "built-in logo"
	if info.Payloads.Logo != nil {
		logoNote = "custom logo"
	}
	var target string
	switch {
	case info.Payloads.Chainload != "":
		target = "chainload=" + info.Payloads.Chainload
	case info.Payloads.Boot != "":
		target = "boot=" + info.Payloads.Boot
	case len(info.Payloads.Kernel) > 0:
		target = fmt.Sprintf("embedded kernel %d KB", len(info.Payloads.Kernel)/1024)
	default:
		target = "bare (no payloads)"
	}
	extra := ""
	if info.BootArgs != "" {
		extra = ", bootargs=" + info.BootArgs
	}
	return fmt.Sprintf("%s (%s, %d KB): %s%s", kind, logoNote, len(b)/1024, target, extra), nil
}
