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

// The logo godeep ships (assets/logo/m1n1.logo, made by tools/mklogo).
func TestRealLogo(t *testing.T) {
	b, err := os.ReadFile("../../../assets/logo/m1n1.logo")
	if err != nil {
		t.Skip(err)
	}
	l, err := ParseLogo(b)
	if err != nil {
		t.Fatal(err)
	}
	if l.Pick(FlagRetina).W != 256 || l.Pick(0).W != 128 {
		t.Fatal("Pick")
	}
	if x, y := Centered(l.L256, 3456, 2234); x != 1600 || y != 989 {
		t.Fatal(x, y)
	}
	if _, err := ParseLogo(b[:100]); err == nil {
		t.Fatal("short logo accepted")
	}
}
