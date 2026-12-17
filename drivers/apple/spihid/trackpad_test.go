package spihid

import (
	"context"
	"encoding/binary"

	"strings"
	"testing"
	"time"

	"godeep/kernel/input"
)

type contact struct {
	x, y  int16
	major uint16
}

// tpReport builds a multitouch report: mouse header, touch header, contacts.
func tpReport(buttons byte, cs ...contact) []byte {
	b := make([]byte, tpContactsAt+tpContact*len(cs))
	b[0] = tpReportID
	b[tpCountAt] = byte(len(cs))
	b[tpButtonsAt] = buttons
	le := binary.LittleEndian
	for i, c := range cs {
		f := b[tpContactsAt+i*tpContact:]
		le.PutUint16(f[4:], uint16(c.x))
		le.PutUint16(f[6:], uint16(c.y))
		le.PutUint16(f[18:], c.major)
	}
	return b
}

func collect(ev <-chan input.Event) []string {
	var out []string
	for {
		select {
		case e := <-ev:
			out = append(out, e.String())
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

func TestTrackpadReports(t *testing.T) {
	b := &input.Broadcaster{Kind: "trackpad"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ev := b.Subscribe(ctx)
	tp := Trackpad{Events: b}
	now := time.Unix(0, 0)
	feed := func(p []byte) {
		t.Helper()
		if ok, _ := tp.Report(p, now); !ok {
			t.Fatalf("report rejected: % x", p[:8])
		}
	}

	// mouse mode: relative motion and a click in the 6-byte header
	feed([]byte{tpReportID, 1, 5, 0xfe, 0, 0})
	feed([]byte{tpReportID, 0, 0, 0, 0, 0})
	got := strings.Join(collect(ev), "; ")
	if got != "button 0 down; motion dx=5 dy=-2; button 0 up" {
		t.Fatalf("mouse mode: %s", got)
	}

	// one finger: down, move right/up by (80, 40) units → (10, -5)
	feed(tpReport(0, contact{100, 200, 300}))
	feed(tpReport(0, contact{180, 240, 300}))
	feed(tpReport(0)) // lifted
	got = strings.Join(collect(ev), "; ")
	if !strings.Contains(got, "motion dx=10 dy=-5") || !strings.Contains(got, "touch 0 up x=180 y=240") {
		t.Fatalf("one finger: %s", got)
	}
	if !tp.touchMode {
		t.Fatal("multitouch mode not noticed")
	}

	// two fingers moving away from the user by 2.5 wheel steps → 2 clicks
	feed(tpReport(0, contact{0, 0, 300}, contact{500, 0, 300}))
	feed(tpReport(0, contact{0, 1000, 300}, contact{500, 1000, 300}))
	got = strings.Join(collect(ev), "; ")
	if strings.Count(got, "wheel dx=0 dy=1") != 2 || strings.Contains(got, "motion") {
		t.Fatalf("two-finger scroll: %s", got)
	}

	// click in the touch header; a contact with touch major 0 isn't touching
	feed(tpReport(1, contact{5, 5, 0}))
	got = strings.Join(collect(ev), "; ")
	if !strings.Contains(got, "button 0 down") || strings.Contains(got, "touch 0 down") {
		t.Fatalf("click: %s", got)
	}

	if ok, reset := tp.Report([]byte{tpResetID, 0}, now); !ok || !reset {
		t.Fatal("reset report not recognized")
	}
	if ok, _ := tp.Report([]byte{0x99, 0, 0, 0, 0, 0}, now); ok {
		t.Fatal("unknown report accepted")
	}
}

func TestWritePacket(t *testing.T) {
	b := WritePacket(DevTP, MsgSetReport, 0x02, 0, 7, 2, mtEnable)
	p, ok := ParsePacket(b)
	if !ok || !p.CRCOK || p.Flags != FlagWrite || p.Device != DevTP || p.Length != 12 {
		t.Fatalf("packet %+v", p)
	}
	m, ok := ParseMessage(p.Flags, p.Device, p.Data)
	if !ok || m.Type != MsgSetReport || m.Sub != 0x02 || m.ID != 7 || string(m.Payload) != "\x02\x01" {
		t.Fatalf("message %+v", m)
	}
	if binary.LittleEndian.Uint16(p.Data[4:]) != 2 {
		t.Fatal("rsplen")
	}
	if crc := binary.LittleEndian.Uint16(p.Data[10:]); crc != CRC16(p.Data[:10]) {
		t.Fatal("message CRC")
	}
}

func TestTapToClick(t *testing.T) {
	a, b := contact{100, 100, 300}, contact{900, 100, 300}
	moved := contact{900, 900, 300}
	for _, c := range []struct {
		name  string
		tap   bool
		gap   time.Duration
		steps [][]contact
		want  string
	}{
		{"one finger", true, 20 * time.Millisecond, [][]contact{{a}, {a}, {}}, "button 0 down button 0 up"},
		{"two fingers", true, 20 * time.Millisecond, [][]contact{{a}, {a, b}, {a}, {}}, "button 1 down button 1 up"},
		{"three fingers", true, 20 * time.Millisecond, [][]contact{{a, b, moved}, {}}, ""},
		{"off", false, 20 * time.Millisecond, [][]contact{{a}, {a}, {}}, ""},
		{"too long", true, 100 * time.Millisecond, [][]contact{{a}, {a}, {a}, {}}, ""},
		{"moved", true, 20 * time.Millisecond, [][]contact{{a}, {moved}, {}}, ""},
	} {
		ev := &input.Broadcaster{}
		ctx, cancel := context.WithCancel(context.Background())
		events := ev.Subscribe(ctx)
		tp := Trackpad{Events: ev, Tuned: func() *input.Tuning { return &input.Tuning{TapToClick: c.tap} }}
		now := time.Now()
		for i, s := range c.steps {
			tp.Report(tpReport(0, s...), now.Add(time.Duration(i)*c.gap))
		}
		var got []string
		for _, e := range collect(events) {
			if strings.HasPrefix(e, "button") {
				got = append(got, e)
			}
		}
		cancel()
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v, want %q", c.name, got, c.want)
		}
	}
}
