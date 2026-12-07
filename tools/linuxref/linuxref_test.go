package linuxref

import (
	"godeep/kernel/rtkit"
	"os"

	"path/filepath"
	"strings"
	"testing"
)

// kprobe lines as tracefs prints them for tools/omarchy's probes (lib.sh):
// the SMC's boot handshake, with an SSD message interleaved, and one
// mailbox-framework kernel line without a name.
const kprobeTrace = `# tracer: nop
#
     kworker/0:1-12      [000] d..1.     1.000100: rtkit_rx: (apple_rtkit_rx+0x0/0x2a0) rtk=0xffff000081230000 msg=0x00100000000c000b ep=0 n8="(fault)" n16="23e400000.smc"
     kworker/0:1-12      [000] d..1.     1.000200: rtkit_tx: (apple_rtkit_send_message+0x0/0x1d8) rtk=0xffff000081230000 ep=0 msg=0x00200000000c000c n8="(fault)" n16="23e400000.smc"
     kworker/1:2-40      [001] d..1.     1.000250: rtkit_rx: (apple_rtkit_rx+0x0/0x2a0) rtk=0xffff000099990000 msg=0x00100000000c000b ep=0 n8="(fault)" n16="27bcc0000.nvme"
     kworker/0:1-12      [000] d..1.     1.001300: rtkit_rx: (apple_rtkit_rx+0x0/0x2a0) rtk=0xffff000081230000 msg=0x0088000000000001 ep=0 n8="(fault)" n16="23e400000.smc"
     kworker/0:1-12      [000] d..1.     1.001400: rtkit_tx: (apple_rtkit_send_message+0x0/0x1d8) rtk=0xffff000081230000 ep=0 msg=0x0088000000000000 n8="(fault)" n16="23e400000.smc"
`

func TestParseAndSplit(t *testing.T) {
	msgs, err := parseLinuxTrace(strings.Split(kprobeTrace, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 5 || !msgs[1].out || msgs[1].data != 0x00200000000c000c || msgs[0].name != "smc" {
		t.Fatalf("parsed %+v", msgs)
	}
	by := splitByDevice(msgs)
	if len(by["smc"]) != 4 || len(by["nvme"]) != 1 {
		t.Fatalf("split: %d smc, %d nvme", len(by["smc"]), len(by["nvme"]))
	}
	out := godeepFormat(by["smc"])
	ev, err := rtkit.ParseTrace(strings.NewReader(out))
	if err != nil || len(ev) != 4 || ev[0].Out || !ev[1].Out || ev[3].Data != 0x0088000000000000 {
		t.Fatalf("godeep format round trip: %v %v\n%s", ev, err, out)
	}
	if !strings.HasPrefix(out, "+0s < ep 0x00 0x00100000000c000b\n+0s > ep") {
		t.Fatalf("format:\n%s", out)
	}
	if _, err := parseLinuxTrace([]string{"  1.0: rtkit_tx: (f) ep=0 msg=zz"}); err == nil {
		t.Fatal("malformed line accepted")
	}
	// a mailbox-framework kernel: rx has only cl=; named after the last sender
	mb, _ := parseLinuxTrace([]string{
		`x-1 [0] .... 2.0: rtkit_tx: (f) rtk=0xa ep=0 msg=0x1 n8="(fault)" n16="23e400000.smc"`,
		`x-1 [0] .... 2.1: rtkit_rx: (f) cl=0xb msg=0x2 ep=0`,
	})
	if by := splitByDevice(mb); len(by["smc?"]) != 1 {
		t.Fatalf("guessed names: %v", by)
	}
}

func TestSanitize(t *testing.T) {
	in := "wlan0: addr 14:7d:da:1a:2b:3c\n\t\tlocal-mac-address = [14 7d da 1a 2b 3c];\n\t\tserial-number = \"C02XYZ\";\nroot=UUID=1234abcd-1234-1234-1234-1234567890ab\n"
	out := sanitize("devicetree.dts", in)
	for _, bad := range []string{"14:7d:da", "[14 7d", "C02XYZ", "1234abcd"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q survived:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, `serial-number = "(removed)";`) {
		t.Fatalf("serial: %s", out)
	}
}

func TestImportRTKitCoverage(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	cap := filepath.Join(from, "20261202-120000-boot")
	os.MkdirAll(cap, 0o755)
	write := func(name, s string) { os.WriteFile(filepath.Join(cap, name), []byte(s), 0o644) }
	write("rtkit-boot.trace", kprobeTrace)
	write("fdt.dtb", "\xd0\x0d\xfe\xed binary") // not imported
	write("bindings.tsv", "device\tcompatible\tdriver\tof_node\n23e400000.smc\tapple,t6000-smc apple,smc\tmacsmc\t/soc/smc\n2xxx.pmp\tapple,t6000-pmp\tapple-pmp\t/soc/pmp\n2yyy.x\tapple,unknown\t-\t/soc/x\n")
	write("interrupts-0.txt", "           CPU0       CPU1\n 45:        100          0  AIC 1234 Level     23e400000.smc\n")
	write("interrupts-1.txt", "           CPU0       CPU1\n 45:        150         10  AIC 1234 Level     23e400000.smc\n")
	dirs, err := importAll(from, to)
	if err != nil || len(dirs) != 1 {
		t.Fatalf("import: %v %v", dirs, err)
	}
	if _, err := os.Stat(filepath.Join(dirs[0], "fdt.dtb")); err == nil {
		t.Fatal("binary device tree imported")
	}
	if again, _ := importAll(from, to); len(again) != 0 {
		t.Fatalf("imported twice: %v", again)
	}
	counts, err := splitCapture(dirs[0])
	if err != nil || counts["smc.boot"] != 4 || counts["nvme.boot"] != 1 {
		t.Fatalf("split: %v %v", counts, err)
	}
	md, err := coverage(dirs[0], "../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`apple,t6000-pmp` | apple-pmp | â€”", "`apple,t6000-smc` | macsmc | `drivers/apple/smc`", "| 23e400000.smc | 1234 | 6.0 | 160 |"} {
		if !strings.Contains(md, want) {
			t.Fatalf("coverage lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "apple,unknown") {
		t.Fatal("a device Linux doesn't drive is listed")
	}
}

func TestDiff(t *testing.T) {
	linux := "+0s < ep 0x00 0x00100000000c000b\n+0s > ep 0x00 0x00200000000c000c\n+1ms < ep 0x00 0x0080000000000001\n+1ms > ep 0x00 0x0080000000000001\n"
	same := "[ 1.0] smc: mbox +0s < ep 0x00 0x00100000000c000b\n[ 1.0] nvme0: mbox +0s > ep 0x00 0x1\n[ 1.0] smc: mbox +0s > ep 0x00 0x00200000000c000c\n[ 1.1] smc: mbox +1ms < ep 0x00 0x0080000000000001\n[ 1.1] smc: mbox +1ms > ep 0x00 0x0080000000000001\n"
	dir := t.TempDir()
	lp, gp := filepath.Join(dir, "l"), filepath.Join(dir, "g")
	os.WriteFile(lp, []byte(linux), 0o644)
	os.WriteFile(gp, []byte(same), 0o644)
	out, ok, err := diffFiles(lp, gp, "smc", false)
	if err != nil || !ok || !strings.Contains(out, "the same: all 4") {
		t.Fatalf("same: %v %v\n%s", ok, err, out)
	}
	// godeep's old bug: LAST set on a non-final page
	os.WriteFile(gp, []byte(strings.Replace(same, "+1ms > ep 0x00 0x0080000000000001", "+1ms > ep 0x00 0x0088000000000001", 1)), 0o644)
	out, ok, _ = diffFiles(lp, gp, "smc", false)
	if ok || !strings.Contains(out, "first difference at message 4") || !strings.Contains(out, "godeep  > ep 0x00 0x0088000000000001") {
		t.Fatalf("different:\n%s", out)
	}
	// the SMC's real symptom: nothing back after INIT
	os.WriteFile(gp, []byte("[ 1.0] smc: mbox +0s > ep 0x00 0x0060000000000220\n"), 0o644)
	out, ok, _ = diffFiles(lp, gp, "smc", false)
	if ok || !strings.Contains(out, "message 1") {
		t.Fatalf("stalled:\n%s", out)
	}
}

// A guess is never the basis of another guess: with no names at all (the
// first Omarchy run's probe read none), every device stays apart under its
// own pointer, and an unnamed device after a named one is guessed only from
// the named one.
func TestSplitNoGuessOnGuess(t *testing.T) {
	none := []linuxMsg{
		{out: true, id: "0xa"}, {id: "0xb"}, {out: true, id: "0xb"}, {id: "0xc"},
	}
	by := splitByDevice(none)
	for _, want := range []string{"unknown-a", "unknown-b", "unknown-c"} {
		if len(by[want]) == 0 {
			t.Errorf("no %s in %v", want, keys(by))
		}
	}
	if len(by) != 3 {
		t.Errorf("got %v, want three unknown devices", keys(by))
	}
	some := []linuxMsg{
		{out: true, id: "0xa", name: "smc"}, {id: "0xb"}, {out: true, id: "0xb"}, {id: "0xc"},
	}
	by = splitByDevice(some)
	if len(by["smc?"]) != 3 || len(by["smc??"]) != 0 {
		t.Errorf("got %v, want 0xb and 0xc both guessed from smc only", keys(by))
	}
}

func keys(m map[string][]linuxMsg) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Kit 2's mbox_tx probe: rtkit.c's own sends appear only as mbox_tx
// (named by mailbox); a send through apple_rtkit_send_message appears as
// rtkit_tx then mbox_tx, and is kept once. mailboxes.tsv maps the SSD's
// mailbox, which isn't at its coprocessor's address + 0x8000 (this Mac:
// 38f408000.mbox serves 393cc0000.nvme).
func TestMailboxTx(t *testing.T) {
	lines := strings.Split(`     kworker/0:1-12      [000] d..1.     1.000100: rtkit_rx: (apple_rtkit_rx+0x0/0x2a0) rtk=0xffff000081230000 msg=0x00100000000c000b ep=0 n8="(fault)" n16="290400000.smc"
     kworker/0:1-12      [000] d..1.     1.000150: mbox_tx: (apple_mbox_send+0x0/0x1c0) mbox=0xffff000070000000 msg=0x00200000000c000c ep=0 name="290408000.mbox"
     kworker/1:2-40      [001] d..1.     1.000200: rtkit_rx: (apple_rtkit_rx+0x0/0x2a0) rtk=0xffff000099990000 msg=0x00100000000c000b ep=0 n8="(fault)" n16="393cc0000.nvme"
     kworker/1:2-40      [001] d..1.     1.000250: mbox_tx: (apple_mbox_send+0x0/0x1c0) mbox=0xffff000071000000 msg=0x00200000000c000c ep=0 name="38f408000.mbox"
     kworker/0:1-12      [000] d..1.     1.000300: rtkit_tx: (apple_rtkit_send_message+0x0/0x1d8) rtk=0xffff000081230000 ep=32 msg=0x0000000000000017 n8="(fault)" n16="290400000.smc"
     kworker/0:1-12      [000] d..1.     1.000301: mbox_tx: (apple_mbox_send+0x0/0x1c0) mbox=0xffff000070000000 msg=0x0000000000000017 ep=32 name="290408000.mbox"
     kworker/0:1-12      [000] d..1.     1.000400: mbox_tx: (apple_mbox_send+0x0/0x1c0) mbox=0xffff000072000000 msg=0x1 ep=0 name="406408000.mbox"`, "\n")
	msgs, err := parseLinuxTrace(lines)
	if err != nil || len(msgs) != 7 || !msgs[1].mbox || !msgs[1].out || msgs[1].dev != "290408000.mbox" {
		t.Fatalf("parsed %+v %v", msgs, err)
	}
	mb := map[string]string{"290408000.mbox": "290400000.smc", "38f408000.mbox": "393cc0000.nvme"}
	by := splitByDevice(resolveMailboxes(msgs, mb))
	smc := godeepFormat(by["smc"])
	if want := "+0s < ep 0x00 0x00100000000c000b\n+0s > ep 0x00 0x00200000000c000c\n+0s > ep 0x20 0x0000000000000017\n"; smc != want {
		t.Errorf("smc:\n%s\nwant:\n%s", smc, want)
	}
	if len(by["nvme"]) != 2 || !by["nvme"][1].out {
		t.Errorf("nvme: %+v", by["nvme"])
	}
	if len(by["mbox"]) != 1 { // a mailbox mailboxes.tsv doesn't list stays apart
		t.Errorf("unmapped mailbox: %v", keys(by))
	}
	// with no mailboxes.tsv, a mailbox is named after the rtkit_tx it followed
	by = splitByDevice(resolveMailboxes(msgs, nil))
	if len(by["smc"]) != 3 {
		t.Errorf("without the map, smc: %+v (all: %v)", by["smc"], keys(by))
	}
}
