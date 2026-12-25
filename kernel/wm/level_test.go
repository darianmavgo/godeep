package wm

import (
	"bytes"
	"image"
	"testing"
)

// A level shows above a window in full screen, leaves the focus and the clicks
// to it, and leaves nothing behind.
func TestLevel(t *testing.T) {
	m := deskScene(t, image.Pt(1728, 1117), 2)
	w := m.add("film", m.ws, 1700, 1050, false)
	m.toggleFullscreen(w, 2)
	draw := func(name string) []byte {
		shot(t, m, name)
		return bytes.Clone(m.screen.Pix())
	}
	before := draw("level-none")
	seen := map[string]bool{string(before): true}
	for _, l := range []Level{{LevelVolume, 0}, {LevelVolume, 30}, {LevelVolume, 60}, {LevelVolume, 100}, {LevelMuted, 60}, {LevelBrightness, 40}} {
		m.damage = image.Rectangle{}
		m.setLevel(&l)
		if !m.level.box.In(m.damage) || !m.level.box.In(m.all()) {
			t.Fatalf("%v at %v, painted %v", l, m.level.box, m.damage)
		}
		p := string(draw("level-" + l.String()))
		if seen[p] {
			t.Errorf("%v looks like another one", l)
		}
		seen[p] = true
		if m.focus != w {
			t.Errorf("%v took the focus", l)
		}
	}
	box := m.level.box
	m.damage = image.Rectangle{}
	m.setLevel(nil)
	if !box.In(m.damage) || m.level.on {
		t.Error("it isn't taken away")
	}
	if !bytes.Equal(before, draw("level-gone")) {
		t.Error("something of it stays")
	}
}
