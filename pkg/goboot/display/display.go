// Package display is m1n1's display policy (src/display.c display_init) and
// its logo payload (fb.c, payload.c payload_logo), for this Mac's internal
// panel. The DCP mode set itself (display_configure) is not ported: when the
// policy asks for one, GoBoot logs why and keeps iBoot's framebuffer.
package display

import (
	"bytes"
	"errors"
	"fmt"

	"godeep/pkg/goboot/bootargs"
)

// FlagRetina is set in boot_args video depth on a 2x panel (fb.h).
const (
	FlagRetina = 0x10000
	DepthMask  = 0xff
)

// Action is what display_init decides.
type Action int

const (
	Keep    Action = iota // iBoot's framebuffer is good: draw on it
	Modeset               // m1n1 would reconfigure through DCP
)

// Decision is an Action and the reason, for the log.
type Decision struct {
	Action Action
	Why    string
}

// Decide is display_init's choice for a Mac with a notch
// ("partially-occluded-display", so the Sequoia power-cycle branch for
// t8103/t8112 never applies) and an internal panel unless external.
func Decide(v bootargs.Video, external bool) Decision {
	switch {
	case v.Width == 640 && v.Height == 1136:
		return Decision{Modeset, "dummy 640x1136 framebuffer from iBoot"}
	case external:
		return Decision{Modeset, "external display"}
	case v.Depth&FlagRetina == 0:
		return Decision{Modeset, "internal panel without the retina flag (macOS 14 iBoot bug)"}
	}
	return Decision{Keep, fmt.Sprintf("already initialized (%dx%d)", v.Width, v.Height)}
}

// Logo payload: a 16-byte magic, then 256x256 and 128x128 RGBX pixels.
const (
	LogoMagic = "m1n1_logo_256128"
	LogoSize  = len(LogoMagic) + 4*256*256 + 4*128*128
)

// Image is RGBX pixels, 4 bytes each, row after row.
type Image struct {
	W, H int
	Pix  []byte
}

// Logos is a logo payload's two sizes.
type Logos struct{ L256, L128 Image }

// ParseLogo reads a logo payload from the start of b.
func ParseLogo(b []byte) (Logos, error) {
	if !bytes.HasPrefix(b, []byte(LogoMagic)) {
		return Logos{}, errors.New("display: not a logo payload")
	}
	if len(b) < LogoSize {
		return Logos{}, fmt.Errorf("display: logo payload is %d bytes, want %d", len(b), LogoSize)
	}
	p := b[len(LogoMagic):]
	return Logos{
		L256: Image{256, 256, p[:4*256*256]},
		L128: Image{128, 128, p[4*256*256 : 4*256*256+4*128*128]},
	}, nil
}

// Pick is the size m1n1 uses: 256 on a retina panel, else 128.
func (l Logos) Pick(depth uint64) Image {
	if depth&FlagRetina != 0 {
		return l.L256
	}
	return l.L128
}

// Centered is where fb_blit_logo puts img on a w x h screen.
func Centered(img Image, w, h int) (x, y int) { return (w - img.W) / 2, (h - img.H) / 2 }
