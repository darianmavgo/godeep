package dcp

import (
	"bytes"
	"image"
	"math/rand/v2"
	"os"
	"testing"

	"godeep/drivers/apple/afk"
	"godeep/drivers/apple/dart"
	"godeep/kernel/fdt"
)

// The HDMI port in this Mac's device tree, as m1n1 left it for Linux.
func TestHDMIConfigThisMac(t *testing.T) {
	b, err := os.ReadFile("../acio/testdata/j316s-linux.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var found []HDMIConfig
	root.Walk(func(n *fdt.Node) {
		if IsHDMI(n) {
			c, err := HDMIConfigFromFDT(n)
			if err != nil {
				t.Fatal(err)
			}
			found = append(found, c)
		}
	})
	if len(found) != 1 {
		t.Fatalf("%d HDMI ports", len(found))
	}
	c := found[0]
	if !c.External || c.CPU != 0x289c00000 || c.ATC != 3 || c.Pipe != 0 || c.Crossbar != 0x130304c000 {
		t.Errorf("config %+v", c)
	}
	if p := c.PHY; p.Core != 0x1303000000 || p.LPDPTX != 0x1303050000 || p.AXI2AF != 0x1300000000 || p.Pipe != 0x1302a84000 || len(p.Power) == 0 {
		t.Errorf("PHY %+v", p)
	}
	if n := [5]int{len(c.PHY.T.AXI2AF), len(c.PHY.T.CommonA), len(c.PHY.T.CommonB), len(c.PHY.T.LaneDP[0]), len(c.PHY.T.LaneDP[1])}; n != [5]int{13, 10, 89, 4, 4} {
		t.Errorf("tunables %v", n)
	}
	if len(c.PowerKeys) != 2 || c.PowerKeys[0] != "gP17" || c.PowerKeys[1] != "gP06" {
		t.Errorf("power %v", c.PowerKeys)
	}
	if c.HPD.Block != 0x2921f0000 || c.HPD.Pin != 15 || c.HPD.Flags != 0 {
		t.Errorf("hotplug %+v", c.HPD)
	}
	if s := c.Sound; s == nil || s.Channel != 102 || len(s.Power) == 0 { // as in Linux's messages to the SIO
		t.Errorf("sound %+v", s)
	}
	// Its own display pipe's DART, not the internal display's.
	if c.DART != 0x28930c000 || c.Display.Base != 0x289304000 || c.Display.Stream != 0 || c.PIODMA.Base != 0x289304000 || c.PIODMA.Stream != 4 || len(c.Display.Fixed) != 0 {
		t.Errorf("DARTs %#x %+v %+v", c.DART, c.Display, c.PIODMA)
	}
	if len(c.Fixed) != 2 || len(c.DispRegs) != 5 || c.DispRegs[0].Phys != 0x288000000 || c.BWScratch != 0x28e3d0990 {
		t.Errorf("fixed %+v, display registers %+v, bandwidth %#x", c.Fixed, c.DispRegs, c.BWScratch)
	}
}

// Where Linux found dcpext0's crash buffer: iova 1f000248000 is pa
// 103de240000 (its log of this Mac).
func TestCrashReportPlace(t *testing.T) {
	fixed := []dart.Region{{Phys: 0x103dcff8000, Bus: 0x300000, Size: 0x1000000}, {Phys: 0x103ddff8000, Bus: 0, Size: 0x300000}}
	if pa, n := fixedAt(fixed, 0x1f000248000&0xffff_ffff, 0x10000); pa != 0x103de240000 || n != 0x10000 {
		t.Errorf("%#x, %#x bytes", pa, n)
	}
	if _, n := fixedAt(fixed, 0x2fff00, 0x10000); n != 0x100 {
		t.Errorf("%#x bytes at the region's end", n)
	}
	if _, n := fixedAt(fixed, 0x5000_0000, 4); n != 0 {
		t.Error("an address outside")
	}
}

func TestDPTXTarget(t *testing.T) {
	if v := dptxTarget(0, 3, 0); v != 0x8030 {
		t.Errorf("target %#x", v)
	}
	for code, want := range map[uint32]int{0x06: 1620, 0x0a: 2700, 0x14: 5400, 0x1e: 8100} {
		if mhz, ok := linkRateMHz(code); mhz != want || !ok {
			t.Errorf("rate %#x: %d %v", code, mhz, ok)
		}
	}
	if _, ok := linkRateMHz(0x19); ok {
		t.Error("rate 0x19")
	}
}

// What the firmware reads back from the calls that don't reach the PHY.
func TestDPTXAnswers(t *testing.T) {
	p := newDPTXPort(t.Logf, nil)
	word := func(b []byte, off int) uint32 { return le.Uint32(b[off:]) }
	if a := p.answer(0, dptxMaxRate, make([]byte, 32)); len(a) != 32 || word(a, 0) != 0 || word(a, 16) != 0x1e {
		t.Errorf("max rate % x", a)
	}
	if a := p.answer(0, dptxMaxLanes, make([]byte, 32)); word(a, 16) != 4 {
		t.Errorf("max lanes % x", a)
	}
	lanes := make([]byte, 32)
	lanes[16] = 4
	if a := p.answer(0, dptxSetActiveLanes, lanes); word(a, 0) != 0 || word(a, 16) != 4 {
		t.Errorf("set lanes % x", a)
	}
	select {
	case <-p.linked:
	default:
		t.Error("four lanes, not linked")
	}
	drive := make([]byte, 48)
	drive[0], drive[32], drive[40] = 9, 2, 1
	if a := p.answer(0, dptxSetDrive, drive); word(a, 0) != 0 || word(a, 32) != 2 {
		t.Errorf("set drive % x", a)
	}
	if a := p.answer(0, dptxGetDrive, make([]byte, 48)); word(a, 0) != 4 || word(a, 32) != 2 || word(a, 40) != 1 {
		t.Errorf("get drive % x", a)
	}
	ones := bytes.Repeat([]byte{1}, 80)
	if a := p.answer(1, dptxSetDrive, ones); word(a, 0) != 0 || a[4] != 1 || a[79] != 1 {
		t.Errorf("group 1 call 3 % x", a)
	}
	if a := p.answer(1, dptxGetDrive, ones); a[0] != 1 || word(a, 16) != 0 || a[31] != 1 || a[32] != 0 || a[79] != 0 {
		t.Errorf("group 1 call 4 % x", a)
	}
	for call := range uint32(30) { // any length from the firmware is survivable
		if call == dptxDidChange || call == dptxSetRate {
			continue
		}
		for n := range 20 {
			for group := range uint16(2) {
				if a := p.answer(group, call, make([]byte, n)); len(a) != n {
					t.Fatalf("call %d/%d of %d bytes: answer of %d", group, call, n, len(a))
				}
			}
		}
	}
}

func TestEPICMessages(t *testing.T) {
	b := epicMsg{category: epicCatReply, subtype: epicStdService, tag: 0x305, data: []byte("12345678")}.encode(7)
	if len(b) != 48 || b[0] != 2 || le.Uint16(b[1:]) != 7 || le.Uint32(b[16:]) != 8 || b[20] != 4 || le.Uint32(b[36:]) != 4 {
		t.Errorf("encoded % x", b)
	}
	m, err := decodeEPIC(b)
	if err != nil || m.category != epicCatReply || m.subtype != epicStdService || m.tag != 0x305 || string(m.data) != "12345678" {
		t.Errorf("%+v %v", m, err)
	}
	c := serviceCall(8, 9, []byte{1, 2}, 16)
	if len(c) != 80 || le.Uint16(c[2:]) != 8 || le.Uint32(c[4:]) != 9 || le.Uint32(c[8:]) != 16 {
		t.Errorf("call % x", c)
	}
	if d, err := serviceReply(c, 8, 9); err != nil || len(d) != 16 || d[1] != 2 {
		t.Errorf("reply % x %v", d, err)
	}
	if _, err := serviceReply(c, 8, 8); err == nil {
		t.Error("a reply to another call")
	}
	le.PutUint32(c[8:], 1<<31)
	if d, _ := serviceReply(c, 8, 9); len(d) != 16 {
		t.Errorf("a reply claiming 2 GB gave %d bytes", len(d))
	}
}

// Firmware 13.5's announcements come as replies (kind 4, seen on boot 20).
func TestReportKinds(t *testing.T) {
	for kind, want := range map[uint32]bool{epicNotify: true, epicReply: true, epicCommand: false, epicNotifyAck: false} {
		if got := isReport(afk.Frame{Kind: kind}, epicMsg{category: epicCatReport, subtype: epicAnnounce}); got != want {
			t.Errorf("kind %d: %v", kind, got)
		}
	}
	if isReport(afk.Frame{Kind: epicReply}, epicMsg{category: epicCatReply, subtype: epicStdService}) {
		t.Error("a command's reply is no report")
	}
}

// An announcement as firmware 13 sends it: the name, then a dictionary.
func TestAnnounce(t *testing.T) {
	u := func(b []byte, v uint32) []byte { return le.AppendUint32(b, v) }
	str := func(b []byte, s string) []byte {
		b = append(u(b, 9<<24|uint32(len(s))), s...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	d := u(u(nil, 0xd3), 1<<31|1<<24|3)
	d = str(str(d, "EPICName"), "dcpdptx-port-epic")
	d = str(str(d, "EPICProviderClass"), dptxClass)
	d = le.AppendUint64(u(str(d, "EPICUnit"), 4<<24|64), 1)
	name := make([]byte, epicNameSize)
	copy(name, "dispext0")
	s, err := parseAnnounce(3, append(name, d...))
	if err != nil || s != (epicService{Channel: 3, Name: "dcpdptx-port-epic", Class: dptxClass, Unit: 1}) {
		t.Errorf("%+v %v", s, err)
	}
	if s, err := parseAnnounce(1, name); err != nil || s.Class != "dispext0" || s.Unit != -1 {
		t.Errorf("without properties: %+v %v", s, err)
	}
	for n := range len(name) + len(d) {
		parseAnnounce(1, append(bytes.Clone(name), d...)[:n]) // no length panics
	}
}

func TestAPCallBounds(t *testing.T) {
	b := make([]byte, 100)
	le.PutUint16(b[6:], 8)
	le.PutUint32(b[8:], 9)
	le.PutUint32(b[12:], 32)
	if group, call, req, ok := parseAPCall(b); !ok || group != 8 || call != 9 || len(req) != 32 {
		t.Errorf("%d %d %v", call, len(req), ok)
	}
	le.PutUint32(b[12:], 33)
	if _, _, _, ok := parseAPCall(b); ok {
		t.Error("longer than the message")
	}
	if _, _, _, ok := parseAPCall(b[:67]); ok {
		t.Error("short header")
	}
}

// Redrawing what the box covered gives the card back, whatever the size.
func TestCard(t *testing.T) {
	for range 20 {
		w, h := 64+rand.IntN(300), 64+rand.IntN(200)
		s := (4*w + 63) &^ 63
		want, got := make([]byte, s*h), make([]byte, s*h)
		testCard(want, w, h, s)
		copy(got, want)
		var box image.Rectangle
		for n := range 50 {
			cardRows(got, w, h, s, box)
			box = boxAt(n, w, h)
			if !box.In(image.Rect(0, 0, w, h)) {
				t.Fatalf("%dx%d: box %v", w, h, box)
			}
			fill(got, s, box, 0xffffffff)
		}
		if bytes.Equal(got, want) {
			t.Fatal("no box")
		}
		cardRows(got, w, h, s, box)
		if !bytes.Equal(got, want) {
			t.Fatalf("%dx%d: the box left marks", w, h)
		}
		if le.Uint32(want) != 0xffffff || le.Uint32(want[(h-1)*s+4*(w-1):]) != 0xffffff || le.Uint32(want[s+4:]) != cardBars[0] {
			t.Fatalf("%dx%d: edges", w, h)
		}
	}
}
