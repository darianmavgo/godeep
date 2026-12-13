//go:build godeep

// Command goboot is GoBoot, m1n1 ported to Go: the first code of godeep's
// that runs on the Mac after iBoot (stage 1, the stub's kernelcache) or after
// the stage-1 loader (stage 2, m1n1/boot.bin on BOOTGODEEP1). README.md
// says how it boots and how to install it; PORTING.md maps m1n1's sources
// to GoBoot's packages.
//
// Phase 1 (this): boot_args and ADT decoded, the console on iBoot's
// framebuffer, the image's own header and payload area found; then it
// halts. It boots nothing yet.
package main

import (
	"encoding/binary"
	"fmt"

	"godeep/assets/logo"
	"godeep/board/goboot"
	"godeep/kernel/adt"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/bootargs"
	"godeep/pkg/goboot/display"
	"godeep/pkg/goboot/image"
	"godeep/pkg/goboot/machine"
	"godeep/pkg/goboot/payload"
)

// commit is set by cmd/godev (-X main.commit=...).
var commit = "dev"

func main() {
	ld := goboot.LoadInfo()
	raw := goboot.BootArgs()
	ba, err := bootargs.Parse(raw, "")
	if err != nil {
		stop("boot_args: " + err.Error())
	}
	if _, err := goboot.StartConsole(ba.Video, "GoBoot "+commit); err != nil {
		goboot.Log("console: " + err.Error() + "\n")
	}
	say("GoBoot %s: entered at EL%d (VHE %v), boot_args at %#x, Image loaded at %#x\n", commit, ld.EL, ld.VHE, ld.BootArgs, ld.Image)

	// The ADT, then boot_args again with the firmware version (iBoot older
	// than 5540 lays boot_args out as revision 1).
	at, err := ba.DevtreePhys()
	if err != nil {
		stop(err.Error())
	}
	// The first GoBoot boots faulted right here (address size, level 1):
	// ask the MMU before touching it, and fall back if it refuses.
	report, ok := goboot.CheckMapped(at, "the ADT")
	say("%s", report)
	if !ok {
		stop("the ADT isn't mapped; the lines above say how the MMU sees it")
	}
	tree, err := adt.Parse(goboot.Phys(at, uint64(ba.DevtreeSize)))
	if err != nil {
		stop("ADT: " + err.Error())
	}
	m, err := machine.From(tree)
	if err != nil {
		stop(err.Error())
	}
	if c := tree.Find("/chosen"); c != nil {
		if seed, ok := c.Prop("random-seed"); ok {
			goboot.MixSeed(seed)
		}
	}
	if ba2, err := bootargs.Parse(raw, m.Firmware); err == nil {
		ba = ba2
	}
	say("boot_args:\n%s", ba)
	say("machine: %s\n", m)
	if err := m.Supported(); err != nil {
		stop(err.Error())
	}

	// This image's own header, where it was loaded: the payloads follow
	// its footprint (pkg/goboot/image).
	base := ld.Image - image.ImageOffset
	foot := binary.LittleEndian.Uint64(goboot.Phys(base+image.LoadHdrOffset+16, 8))
	if foot > 64<<20 {
		foot = image.ImageOffset // nonsense: let Parse report it
	}
	hdr, err := image.Parse(goboot.Phys(base, foot))
	if err != nil {
		say("image header: %v\n", err)
	} else {
		say("image: %s\n  loaded at %#x, payloads at %#x\n", hdr, base, base+hdr.Footprint)
	}

	disp := display.Decide(ba.Video, adtx.Has(tree.Find("/arm-io/disp0"), "external"))
	if disp.Action == display.Modeset {
		say("display: m1n1 would set a mode (%s); the DCP mode set isn't ported, keeping iBoot's framebuffer\n", disp.Why)
	} else {
		say("display: %s\n", disp.Why)
	}
	var (
		l       display.Logos
		logoSrc string
	)
	if err == nil {
		if pl, lerr := display.ParseLogo(goboot.Phys(base+hdr.Footprint, uint64(display.LogoSize))); lerr == nil {
			l, logoSrc = pl, "payload"
		}
	}
	if logoSrc == "" {
		if bl, lerr := display.ParseLogo(logo.GoBoot); lerr == nil {
			l, logoSrc = bl, "built-in"
		}
	}
	if logoSrc != "" {
		img := l.Pick(ba.Video.Depth)
		goboot.ShowLogo(img.W, img.H, img.Pix)
		say("display: %s logo drawn (%dx%d)\n", logoSrc, img.W, img.H)
	}

	pl, err := initPlatform(tree, ba)
	if err != nil {
		stop("platform: " + err.Error())
	}
	if err == nil {
		set, werr := payload.Walk(goboot.Phys(base+hdr.Footprint, 64<<20))
		if werr != nil {
			say("payload: %v\n", werr)
		} else {
			runPayloads(pl, base, set)
		}
	}

	cur, prev := goboot.BootLog()
	_ = cur
	if prev != "" {
		say("previous GoBoot boot log:\n%s\n", prev)
	}
	stop("nothing to boot: chainload= failed or kboot (phase 5) isn't built yet. Hold the power button to turn off.")
}

func say(format string, a ...any) { goboot.Log(fmt.Sprintf(format, a...)) }

func stop(msg string) {
	goboot.Log("goboot: " + msg + "\n")
	goboot.Halt()
}
