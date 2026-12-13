package display

import (
	"os"
	"testing"

	"godeep/pkg/goboot/bootargs"
)

func TestDecide(t *testing.T) {
	retina := bootargs.Video{Width: 3456, Height: 2234, Depth: 30 | FlagRetina}
	cases := []struct {
		v    bootargs.Video
		ext  bool
		want Action
	}{
		{retina, false, Keep},
		{retina, true, Modeset},
		{bootargs.Video{Width: 640, Height: 1136, Depth: 32 | FlagRetina}, false, Modeset},
		{bootargs.Video{Width: 3456, Height: 2234, Depth: 30}, false, Modeset},
	}
	for _, c := range cases {
		if d := Decide(c.v, c.ext); d.Action != c.want {
			t.Errorf("%+v ext=%v: %v (%s)", c.v, c.ext, d.Action, d.Why)
		}
	}
}

// The logos godeep ships (assets/logo/m1n1.logo and assets/logo/goboot.logo,
// made by tools/mklogo).
func TestRealLogo(t *testing.T) {
	for _, path := range []string{"../../../assets/logo/m1n1.logo", "../../../assets/logo/goboot.logo"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Skip(err)
		}
		l, err := ParseLogo(b)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if l.Pick(FlagRetina).W != 256 || l.Pick(0).W != 128 {
			t.Fatalf("%s: Pick", path)
		}
		if x, y := Centered(l.L256, 3456, 2234); x != 1600 || y != 989 {
			t.Fatalf("%s: Centered %d %d", path, x, y)
		}
		// Corner pixel is composited onto black; center pixel has image color.
		if p := l.L256.Pix[:4]; p[0] != 0 || p[1] != 0 || p[2] != 0 {
			t.Fatalf("%s: corner pixel = %v, want black", path, p)
		}
		mid := (128*256 + 128) * 4
		if p := l.L256.Pix[mid : mid+3]; p[0] == 0 && p[1] == 0 && p[2] == 0 {
			t.Fatalf("%s: center pixel is black", path)
		}
		if _, err := ParseLogo(b[:100]); err == nil {
			t.Fatalf("%s: short logo accepted", path)
		}
	}
}
