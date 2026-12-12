// Command goboot is the host side of GoBoot (cmd/goboot, README.md there):
//
//	godeep goboot wrap -link ADDR -o goboot.bin goboot.img
//	        a godeep arm64 Image (tools/mkimage) -> GoBoot's raw image
//	        (pkg/goboot/image): reset page, entry at 0x800, AURALOAD
//	        header, the Image at 0x4000. make goboot runs this.
//	godeep goboot info FILE
//	        what a raw image or boot.bin is: m1n1 or GoBoot, footprint,
//	        Image, and the payloads after it.
//	godeep goboot rebase -goboot goboot.bin -o OUT BOOT.BIN
//	        BOOT.BIN (an m1n1 boot.bin: m1n1 | logo | DTBs | kernel or
//	        boot=) with GoBoot in m1n1's place, payloads kept. tools/m1n1boot
//	        then works on OUT as on any boot.bin.
//
// Nothing here writes to a disk other than -o.
package goboot

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"

	"godeep/kernel/fdt"
	"godeep/pkg/goboot/image"
	"godeep/pkg/goboot/payload"
)

func Main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "wrap":
		err = runWrap(args)
	case "info", "-info":
		err = runInfo(args)
	case "rebase":
		err = runRebase(args)
	case "proxy":
		err = runProxy(args)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "goboot:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  godeep goboot wrap -link ADDR -o goboot.bin goboot.img
  godeep goboot info FILE
  godeep goboot rebase -goboot goboot.bin -o OUT BOOT.BIN
  godeep goboot proxy [-dev TTY | -tcp HOST:PORT] nop|chipid|bootargs|base|read32 A|write32 A V|dump A N FILE|load A FILE`)
	os.Exit(2)
}

func runWrap(args []string) error {
	fs := flag.NewFlagSet("wrap", flag.ExitOnError)
	link := fs.String("link", "", "the Image's link address (board/goboot entry_arm64.s IMAGE_BASE)")
	out := fs.String("o", "", "output raw image")
	fs.Parse(args)
	if fs.NArg() != 1 || *out == "" || *link == "" {
		usage()
	}
	base, err := strconv.ParseUint(*link, 0, 64)
	if err != nil {
		return fmt.Errorf("-link: %v", err)
	}
	img, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	raw, err := image.Wrap(img, base)
	if err != nil {
		return err
	}
	in, err := image.Parse(raw)
	if err != nil {
		return fmt.Errorf("wrapped image doesn't parse back: %v", err)
	}
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %s\n", *out, in)
	return nil
}

func runInfo(args []string) error {
	if len(args) != 1 {
		usage()
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	s, err := Describe(b)
	if err != nil {
		return err
	}
	fmt.Printf("%s: %s\n", args[0], s)
	return nil
}

// Describe says what b is: a raw image's header and a summary of its payloads.
func Describe(b []byte) (string, error) {
	in, err := image.Parse(b)
	if err != nil {
		return "", err
	}
	s := in.String()
	if p := in.Payloads(b); len(p) > 0 {
		s += "\n  payloads: " + summarizePayloads(p)
	} else {
		s += "\n  payloads: none (a bare image: nothing to boot; m1n1boot adds them)"
	}
	return s, nil
}

// summarizePayloads is GoBoot's own payload walk (pkg/goboot/payload, as
// m1n1's payload.c): the logo, device trees, kernel, config lines.
func summarizePayloads(p []byte) string {
	set, err := payload.Walk(p)
	logo := 0
	if set.Logo != nil {
		logo = 1
	}
	var lines []string
	for _, v := range set.Vars {
		lines = append(lines, v.Key+"="+v.Value)
	}
	var dts []string
	for _, d := range set.DTBs {
		if len(d.Compatible) > 0 {
			dts = append(dts, d.Compatible[0])
		}
	}
	s := fmt.Sprintf("%d bytes (walk ends at %d): logo %d, device trees %d %q, kernel %d bytes, config %q", len(p), set.End, logo, len(set.DTBs), dts, len(set.Kernel), lines)
	if set.ConfigLost {
		s += " (a config line was lost)"
	}
	if err != nil {
		s += "; walk error: " + err.Error()
	}
	return s
}

func runRebase(args []string) error {
	fs := flag.NewFlagSet("rebase", flag.ExitOnError)
	gb := fs.String("goboot", "bin/goboot/goboot.bin", "GoBoot raw image (make goboot)")
	out := fs.String("o", "", "output boot.bin")
	fs.Parse(args)
	if fs.NArg() != 1 || *out == "" {
		usage()
	}
	g, err := os.ReadFile(*gb)
	if err != nil {
		return err
	}
	base, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	res, err := Rebase(g, base)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, res, 0o644); err != nil {
		return err
	}
	s, _ := Describe(res)
	fmt.Printf("%s: %s\n", *out, s)
	return nil
}

// Rebase puts GoBoot (a bare raw image) in place of the loader at the
// start of boot (a raw image with payloads: m1n1's, or an older GoBoot's),
// keeping every payload byte.
func Rebase(goboot, boot []byte) ([]byte, error) {
	g, err := image.Parse(goboot)
	if err != nil {
		return nil, fmt.Errorf("-goboot: %v", err)
	}
	if !g.GoBoot {
		return nil, errors.New("-goboot is not a GoBoot image (no GOBOOT block)")
	}
	if len(g.Payloads(goboot)) > 0 {
		return nil, errors.New("-goboot already carries payloads: give the bare image make goboot writes")
	}
	var p []byte
	if b, err := image.Parse(boot); err == nil {
		p = b.Payloads(boot)
	} else if off, ok := firstPayloadDTB(boot); ok {
		// An m1n1 without the AURALOAD header (upstream, as the Asahi
		// installer puts on macOS's side): its payloads start with the
		// device trees, so they start at the first one.
		p = boot[off:]
	} else {
		return nil, fmt.Errorf("boot.bin: %v, and no device tree payload after the loader to say where its payloads start", err)
	}
	if len(p) == 0 {
		return nil, errors.New("boot.bin has no payloads to keep")
	}
	return append(append([]byte{}, goboot...), p...), nil
}

// firstPayloadDTB finds where the payloads of a loader without a load
// header start: the first device tree that parses, from which the payload
// walk reads to a kernel or a boot= line without an error.
func firstPayloadDTB(b []byte) (int, bool) {
	for i := 0x4000; i+40 <= len(b); i++ {
		if binary.BigEndian.Uint32(b[i:]) != 0xd00dfeed {
			continue
		}
		size := int(binary.BigEndian.Uint32(b[i+4:]))
		if size < 40 || size > len(b)-i {
			continue
		}
		if _, err := fdt.Parse(b[i : i+size]); err != nil {
			continue
		}
		s, err := payload.Walk(b[i:])
		if err != nil || (s.Kernel == nil && s.Boot == "") {
			return 0, false
		}
		return i, true
	}
	return 0, false
}
