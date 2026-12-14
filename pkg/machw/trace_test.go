package machw

import (
	"context"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/dev"
)

func TestDriverLinesSince(t *testing.T) {
	devices := map[string]bool{"pcie0": true, "bt0": true}
	text := "" +
		"[     1.200] vfs: mounted nvme0p5 on GODEEPDATA\n" +
		"[     8.250] pcie0: t6000: axi 0x5c0000000 phy 0x580080000 phy-ip 0x5800c0000 fuse 0x23d2bc000 tunables axi2af 0 common 24 phy 48 pll 24 auspma 24 ports 2\n" +
		"[     8.251] pcie0: t6000: phy clk0\n" +
		"[     9.000] logd: saving the kernel log\n" +
		"[    10.500] bt0: loading brcmbt4387c2-apple,madagascar-u.bin\n"
	lines, next := DriverLinesSince([]byte(text), 0, 0, devices)
	if next != len(text) {
		t.Fatalf("next %d, want %d", next, len(text))
	}
	if len(lines) != 3 {
		t.Fatalf("%d lines, want 3: %+v", len(lines), lines)
	}
	if lines[0].Device != "pcie0" || lines[0].TMS != 8250 || !strings.Contains(lines[0].Line, "fuse 0x23d2bc000") {
		t.Fatalf("first line: %+v", lines[0])
	}
	if lines[1].Line != "pcie0: t6000: phy clk0" || lines[1].TMS != 8251 {
		t.Fatalf("second line: %+v", lines[1])
	}
	if lines[2].Device != "bt0" {
		t.Fatalf("third line: %+v", lines[2])
	}

	// A second flush reads only the suffix.
	more := text + "[    11.000] pcie0: port 0: waiting for status\n"
	lines, next = DriverLinesSince([]byte(more), 0, len(text), devices)
	if next != len(more) || len(lines) != 1 || lines[0].Line != "pcie0: port 0: waiting for status" {
		t.Fatalf("suffix: next %d lines %+v", next, lines)
	}

	// A cursor that the ring has dropped reads the lines still buffered.
	kept := []byte("[    12.000] pcie0: port 0: waiting for link idle\n")
	lines, next = DriverLinesSince(kept, 1000, 10, devices)
	if next != 1000+len(kept) || len(lines) != 1 || !strings.Contains(lines[0].Line, "link idle") {
		t.Fatalf("wrapped: next %d lines %+v", next, lines)
	}
}

func TestTraceUpdatesStartingRow(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite3.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pcie := classifyFDTNode("/soc/pcie@590000000", "apple,t6000-pcie", "apple,t6000-pcie", "0x590000000", "okay")
	if err := SeedFromRows(ctx, db, []Row{pcie}); err != nil {
		t.Fatal(err)
	}
	// An earlier boot confirmed the block.
	if _, err := SyncLive(ctx, db, BootInfo{
		BootID:    "boot-old",
		Timestamp: "2026-12-05 12:37",
		Rev:       "m1n1",
		AppleM1:   true,
		Statuses: []dev.Status{{
			Name: "pcie0", Compatible: "apple,t6000-pcie", State: dev.Ready,
			Reg: []dev.Range{{Base: 0x590000000}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	statuses := []dev.Status{{
		Name: "pcie0", Compatible: "apple,t6000-pcie", State: dev.Starting,
		Reg: []dev.Range{{Base: 0x590000000}},
	}}
	line := "pcie0: t6000: phy clk0"
	if _, err := AppendTraces(ctx, db, "boot-hang", []Trace{{
		TMS: 8251, Device: "pcie0", Line: "pcie0: t6000: axi 0x5 phy 0x6 phy-ip 0x7 fuse 0x8 tunables axi2af 0 common 0 phy 0 pll 24 auspma 24 ports 2",
	}, {
		TMS: 8252, Device: "pcie0", Line: line,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncLive(ctx, db, BootInfo{
		BootID:    "boot-hang",
		Timestamp: "2026-12-14 15:00",
		Rev:       "test",
		AppleM1:   true,
		Statuses:  statuses,
		LastLine:  map[string]string{"pcie0": line},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := QueryRows(ctx, db, Filter{Search: "t6000-pcie"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %+v %v", rows, err)
	}
	got := rows[0]
	if got.BootStatus != StatusStarting {
		t.Fatalf("status %q, want starting", got.BootStatus)
	}
	if got.LastBootState != line {
		t.Fatalf("state %q", got.LastBootState)
	}
	if got.ConfirmedAt != "2026-12-05 12:37" {
		t.Fatalf("confirmed_at %q", got.ConfirmedAt)
	}
	tr, err := QueryTraces(ctx, db, "", "pcie0", 10)
	if err != nil || len(tr) != 2 || tr[1].Line != line || tr[1].BootID != "boot-hang" {
		t.Fatalf("traces %+v %v", tr, err)
	}

	// A later flush, with the driver still starting, keeps the newest line.
	next := "pcie0: port 0: waiting for status"
	if n, err := ApplyLastLines(db, "2026-12-14 15:00", "test", map[string]string{"pcie0": next}, statuses); err != nil || n != 1 {
		t.Fatalf("apply %d %v", n, err)
	}
	rows, err = QueryRows(ctx, db, Filter{Search: "t6000-pcie"})
	if err != nil || rows[0].BootStatus != StatusStarting || rows[0].LastBootState != next {
		t.Fatalf("after apply: %+v %v", rows, err)
	}
}
