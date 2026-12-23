package sh

import (
	"bytes"
	"context"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"golang.org/x/image/font/sfnt"

	"godeep/assets/dtb"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/font"
	"godeep/kernel/irq"
	"godeep/pkg/machw"
)

func aboutTree(t *testing.T) *hwTree {
	t.Helper()
	tr, err := readHWTree(Env{})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// Every node of the Mac's tree is a line, and no line twice.
func TestAboutWholeTree(t *testing.T) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatal(err)
	}
	tr, seen := aboutTree(t), map[string]bool{}
	for _, n := range tr.nodes {
		if seen[n.id] {
			t.Errorf("%s twice", n.id)
		}
		seen[n.id] = true
	}
	root.Walk(func(n *fdt.Node) {
		if !seen[n.Path] {
			t.Errorf("%s isn't shown", n.Path)
		}
	})
	grouped := 0
	for _, g := range hwGroups[2 : len(hwGroups)-1] {
		grouped += len(tr.inGroup(nil, g.id))
	}
	rows := 0
	for _, n := range tr.nodes {
		if n.row != nil {
			rows++
		}
	}
	if rows == 0 || grouped != rows {
		t.Errorf("%d devices, %d in the sidebar's groups", rows, grouped)
	}
	t.Logf("%d nodes, %d devices", len(tr.nodes), rows)
}

// Every driver location is a file or directory of the repository.
func TestAboutDriverPathsExist(t *testing.T) {
	for _, n := range aboutTree(t).nodes {
		if n.driver == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(n.driver))); err != nil {
			t.Errorf("%s: %v", n.id, err)
		}
	}
}

func TestAboutIcons(t *testing.T) {
	ttf, _ := font.DefaultTTF()
	f, err := sfnt.Parse(ttf)
	if err != nil {
		t.Fatal(err)
	}
	var b sfnt.Buffer
	kinds := []hwKind{kindChip}
	for _, g := range hwGroups {
		kinds = append(kinds, g.kind)
	}
	for _, r := range kindRules {
		kinds = append(kinds, r.kind)
	}
	for _, k := range kinds {
		g, err := f.GlyphIndex(&b, k.icon)
		if err != nil || g == 0 {
			t.Errorf("%s: no glyph %x", k.name, k.icon)
			continue
		}
		name, _ := f.GlyphName(&b, g)
		t.Logf("%s: %s", k.name, name)
	}
	for id, want := range map[string]string{
		"/cpus/cpu@0": "Icestorm efficiency core", "/cpus/cpu@10100": "Firestorm performance core",
		"/soc/ane@285c04000": "Neural Engine", "/soc/gpu@406400000": "GPU", "/soc/nvme@393cc0000": "SSD",
		"/soc/iommu@285800000": "IOMMU (DMA isolation)", "/soc/isp@384000000": "Camera", "/soc/dcp@38bc00000": "Display",
		"/soc/spmi@2920a1300/pmic@f": "Power", "/": "Computer",
		"/soc/mbox@38bc08000": "Coprocessor mailbox", "/soc/sep@396400000": "Security hardware",
	} {
		for _, n := range aboutTree(t).nodes {
			if n.id == id && n.kind.name != want {
				t.Errorf("%s is a %s, want %s", id, n.kind.name, want)
			}
		}
	}
}

// A status is only what something reported: live, or recorded with a date.
func TestAboutStatus(t *testing.T) {
	s := dev.Status{Name: "nvme0", State: dev.Ready, IRQ: []int{7}}
	st := liveStatus(s, machw.Trace{TMS: 1500, Line: "nvme0: 4 queues"}, map[int]irq.LineStat{7: {ID: 7, Count: 12}})
	if st.level != ioGood || st.text != "ready: 4 queues" || !strings.Contains(st.more[len(st.more)-1][1], "12 taken") {
		t.Errorf("ready: %+v", st)
	}
	s.State, s.Err = dev.Failed, context.DeadlineExceeded
	if st := liveStatus(s, machw.Trace{Line: "nvme0: 4 queues"}, nil); st.level != ioBad || !strings.Contains(st.text, "deadline") {
		t.Errorf("failed: %+v", st)
	}
	was := deskClock.Load()
	t.Cleanup(func() { deskClock.Store(was) })
	_, ny, err := loadZone("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	deskClock.Store(&clockPref{loc: ny})
	l := &hwLive{boot: time.Date(2026, 12, 23, 18, 26, 0, 0, time.UTC)}
	for _, c := range []struct {
		n    hwNode
		want string
	}{
		{hwNode{row: &machw.Row{LastBootState: "online (10 cores active)", LastBootAt: "2026-12-23 18:26"}}, "this boot, 13:26: online (10 cores active) (inferred)"},
		{hwNode{row: &machw.Row{LastBootState: "ready", LastBootAt: "2026-12-23 18:25"}}, "23 Dec 2026 13:25: ready"},
		{hwNode{row: &machw.Row{LastBootState: "ready", LastBootAt: "2026-12-20 02:10"}}, "19 Dec 2026 21:10: ready"},
		{hwNode{row: &machw.Row{LastBootState: "ready", LastBootAt: "2026-12-13 21:50"}}, "13 Dec 2026 21:50: ready"}, // written by hand, in New York's time
		{hwNode{}, "none recorded"},
		{hwNode{row: &machw.Row{BootStatus: machw.StatusConfirmed}}, "none recorded"},
		{hwNode{row: &machw.Row{LastBootState: "no driver", LastBootAt: "2026-12-19 14:27"}}, "none recorded"},
		{hwNode{off: true, row: &machw.Row{}}, "off: disabled in the device tree"},
		{hwNode{row: &machw.Row{LastBootState: "ready", LastBootAt: "2026-12-19 14:27"}}, "19 Dec 2026 09:27: ready"},
		{hwNode{row: &machw.Row{LastBootState: "RTKit active for gpu0 (AGX)", LastBootAt: "2026-12-19 14:27"}}, "19 Dec 2026 09:27: RTKit active for gpu0 (AGX) (inferred)"},
		{hwNode{row: &machw.Row{LastBootState: "ready", LastBootAt: "1970-01-01 02:23"}}, "date unknown (the clock wasn't set): ready"},
	} {
		c.n.id = "/x"
		l.saved = hwSaved{c.n.id: c.n.row}
		if got := l.status(&c.n).text; got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestAboutText(t *testing.T) {
	var out bytes.Buffer
	if err := aboutCmd(context.Background(), Env{Out: &out}, nil, []string{"gpu"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Neural Engine", "drivers/apple/ane", "drivers/apple/agx", "isn't the Mac"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := aboutCmd(context.Background(), Env{Out: &out, Commit: "abc1234"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Software", "abc1234", "Hardware", "8 Firestorm (performance), 2 Icestorm"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	if err := aboutCmd(context.Background(), Env{Out: &out}, nil, []string{"nope"}); err == nil {
		t.Error("an unknown category was taken")
	}
}

func TestAboutWindow(t *testing.T) {
	closed := false
	a := newAboutApp(Env{}, groupTree)(gioTheme(deskTheme(t), nil, nil), func() { closed = true }).(*aboutApp)
	d := &appDriver{t: t, app: a, size: image.Pt(1240, 780)}
	d.frame()
	d.shot("about-opening")
	if !a.read() {
		t.Fatal(*a.fail.Load())
	}
	d.frame() // the devices are there before their records
	tr := a.tree.Load()
	pending := func() (n int) {
		for _, x := range tr.nodes {
			if strings.Contains(a.live.Load().status(x).text, "reading the saved") {
				n++
			}
		}
		return n
	}
	if n := pending(); n == 0 || len(a.shown(tr, a.live.Load())) != len(tr.nodes) {
		t.Errorf("%d devices wait for their records", n)
	}
	d.shot("about-reading")
	a.readSaved(context.Background())
	a.read()
	if n := pending(); n != 0 {
		t.Errorf("%d devices still wait for their records", n)
	}
	d.frame()
	d.shot("about-tree")
	d.key(key.NameDownArrow, 0)
	if a.chosen != a.tree.Load().nodes[0].id {
		t.Errorf("the down arrow chose %q", a.chosen)
	}
	for _, g := range hwGroups[2:] {
		d.key(key.NameDownArrow, key.ModCommand)
		if want := hwGroupIndex(g.id); a.group != want {
			t.Fatalf("group %d, want %d", a.group, want)
		}
		d.key(key.NameDownArrow, 0)
		d.shot("about-" + g.id)
	}
	a.pick(0)
	d.frame()
	d.shot("about-overview")
	a.find.SetText("neural")
	d.frame()
	if n := a.shown(a.tree.Load(), a.live.Load()); len(n) == 0 || len(n) > 10 {
		t.Errorf("%d devices match neural", len(n))
	}
	d.shot("about-search")
	d.key(key.NameEscape, 0)
	if closed || a.find.Text() != "" {
		t.Error("Esc should clear the search first")
	}
	d.key(key.NameEscape, 0)
	if !closed {
		t.Error("Esc didn't close the window")
	}
}
