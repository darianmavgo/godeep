package wm

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deskScene is a manager in godeep's own style, drawing in its offscreen
// buffer.
func deskScene(t *testing.T, size image.Point, scale int) *Manager {
	return modeScene(t, size, scale, DefaultBar, func(*Theme) {})
}

func modeScene(t *testing.T, size image.Point, scale int, bar string, change func(*Theme)) *Manager {
	t.Helper()
	sheet, err := Style("godeep")
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := FromSheet(sheet, scale)
	if err != nil {
		t.Fatal(err)
	}
	change(&th)
	m := NewWith(nil, Options{Theme: th, Now: func() time.Time { return time.Date(2026, 12, 17, 9, 41, 0, 0, time.UTC) }})
	if m.barDoc, err = Doc(bar); err != nil {
		t.Fatal(err)
	}
	m.size = size
	m.screen = newSceneSurface(size)
	return m
}

// shot writes the scene to $WM_PNG/name.png, to look at.
func shot(t *testing.T, m *Manager, name string) {
	t.Helper()
	m.damage = m.screen.Bounds()
	m.flush()
	dir := os.Getenv("WM_PNG")
	if dir == "" {
		return
	}
	img := image.NewRGBA(m.screen.Bounds())
	for i, p := 0, m.screen.Pix(); i < len(p); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = p[i+2], p[i+1], p[i], 0xff
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func wifiLines() ([]string, []bool) {
	lines := []string{"▸ Home\t▂▄▆█ WPA2/WPA3", "Leave Home", "", "Networks", "  Cafe\t▂▄__ open", "  Neighbor\t▂___ WPA2 saved",
		"", "Look again", "Turn Wi-Fi off", "Wi-Fi Settings…"}
	return lines, []bool{false, true, false, false, true, true, false, true, true, true}
}

func TestMenuGroups(t *testing.T) {
	lines, hot := wifiLines()
	g := menuGroups(lines, func(i int) bool { return hot[i] })
	if len(g) != 3 || len(g[0]) != 2 || len(g[1]) != 3 || len(g[2]) != 3 {
		t.Fatalf("groups %+v", g)
	}
	if g[1][0].kind != menuHead || g[1][1].left != "Cafe" || g[1][1].right != "▂▄__ open" {
		t.Errorf("the networks: %+v", g[1])
	}
	if g[2][0].kind != menuItem {
		t.Error("a clickable line became a heading")
	}
	g = menuGroups([]string{"Keys:", "  a\tb", "", "Press Esc"}, func(int) bool { return false })
	if len(g) != 2 || g[0][0].kind != menuHead || g[0][0].left != "Keys" || g[1][0].kind != menuNote {
		t.Errorf("%+v", g)
	}
}

// A click lands on the line that is drawn there, whatever the menu's shape;
// between lines it does nothing and outside it closes.
func TestMenuClicks(t *testing.T) {
	long := []string{"Apps:"}
	for i := range 60 {
		if i%12 == 11 {
			long = append(long, "")
		}
		long = append(long, "  key\tline")
	}
	short, _ := wifiLines()
	for _, c := range []struct {
		lines []string
		size  image.Point
		scale int
	}{{short, image.Pt(1728, 1117), 1}, {short, image.Pt(800, 400), 1}, {long, image.Pt(1728, 1117), 1}, {long, image.Pt(3456, 2234), 2}, {long, image.Pt(640, 300), 1}} {
		m := deskScene(t, c.size, c.scale)
		got := -2
		m.opt.OverlayClick = func(i int) { got = i }
		m.overlayTitle, m.overlayLines = "Menu", c.lines
		l := m.overlayLayout()
		if !l.box.In(m.screen.Bounds()) || l.box.Min.Y < m.barHeight() {
			t.Errorf("%v: the box is %v", c.size, l.box)
		}
		for i, r := range l.rows {
			if !r.r.In(l.box) {
				t.Errorf("%v: line %d is outside the box: %v", c.size, r.line, r.r)
			}
			for _, o := range l.rows[:i] {
				if r.r.Overlaps(o.r) {
					t.Errorf("%v: lines %d and %d overlap", c.size, r.line, o.line)
				}
			}
			m.handleOverlayClick(rectCenter(r.r))
			if got != r.line {
				t.Errorf("%v: a click on line %d gave %d", c.size, r.line, got)
			}
		}
		m.handleOverlayClick(image.Pt(1, c.size.Y-1))
		if got != -1 {
			t.Errorf("%v: a click outside gave %d", c.size, got)
		}
		if want := len(strings.Fields(strings.Join(c.lines, " "))); want > 0 && c.size.X >= 1728 {
			n := 0
			for _, s := range c.lines {
				if s != "" {
					n++
				}
			}
			if len(l.rows) != n {
				t.Errorf("%v: %d of %d lines shown", c.size, len(l.rows), n)
			}
		}
	}
}

// Only lines that do something are tinted under the pointer, and moving
// on repaints both.
func TestMenuHover(t *testing.T) {
	m := deskScene(t, image.Pt(1728, 1117), 1)
	m.overlayTitle, m.overlayOver = "Wi-Fi", -1
	m.overlayLines, m.overlayHot = wifiLines()
	shot(t, m, "menu-plain")
	plain := string(m.screen.Pix())
	l := m.overlayLayout()
	for _, r := range l.rows {
		m.damage = image.Rectangle{}
		m.overlayHover(rectCenter(r.r))
		want := -1
		if m.overlayHot[r.line] {
			want = r.line
		}
		if m.overlayOver != want {
			t.Errorf("over line %d: %d is tinted", r.line, m.overlayOver)
		}
		m.flush()
	}
	shot(t, m, "menu-hover")
	m.overlayHover(image.Pt(0, 0))
	m.flush()
	if string(m.screen.Pix()) != plain {
		t.Error("a tint is left behind")
	}
}

// The scene people see: two windows, a notice, the bar.
func TestDeskScene(t *testing.T) {
	m := deskScene(t, image.Pt(1728, 1117), 1)
	for i := range 2 {
		w := &Window{m: m, title: "term", w: 10, h: 10, ws: m.ws}
		m.wins = append(m.wins, w)
		if i == 1 {
			m.focus = w
		}
	}
	m.retile()
	for _, w := range m.wins {
		w.w, w.h = w.content().Dx(), w.content().Dy()
		w.shown = make([]byte, 4*w.w*w.h)
		for i := 0; i < len(w.shown); i += 4 {
			w.shown[i], w.shown[i+1], w.shown[i+2], w.shown[i+3] = 0x31, 0x2d, 0x2b, 0xff
		}
	}
	m.toasts.list = []Toast{{App: "Wi-Fi", Title: "Joined Home", Body: "192.168.1.7, the strongest of the saved networks."}}
	m.layoutToasts()
	shot(t, m, "desk")
}
