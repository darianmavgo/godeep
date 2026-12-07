package linuxref

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A Linux mailbox message, from tools/omarchy's kprobes (lib.sh probes):
//
//	<task>-<pid> [cpu] <flags> 12.345678: rtkit_tx: (apple_rtkit_send_message+0x0/0x1c8) rtk=0xffff... ep=0 msg=0x... n8="(fault)" n16="23e400000.smc"
//	<task>-<pid> [cpu] <flags> 12.345690: rtkit_rx: (apple_rtkit_rx+0x0/0x2a0) rtk=0xffff... msg=0x... ep=0 n8=... n16=...
//
//	<task>-<pid> [cpu] <flags> 12.345680: mbox_tx: (apple_mbox_send+0x0/0x1c0) mbox=0xffff... msg=0x... ep=0 name="290408000.mbox"
//
// mbox_tx (kit 2, 2026-12-03) sees every send, including the ones rtkit.c
// makes itself that rtkit_tx misses; it names the mailbox, and the
// capture's mailboxes.tsv (lib.sh mailboxes) names the coprocessor behind
// it. A send both probes saw is kept once.
//
// The mailbox-framework kernels (lib.sh API "mbox") have no names on the
// receive side, only the mbox client pointer (cl=): each such client is
// named after the device that sent last before its first message.
type linuxMsg struct {
	at   float64 // seconds since boot
	out  bool    // AP to coprocessor
	ep   uint8
	data uint64
	id   string // rtk= or cl= pointer; "mbox:NAME" for mbox_tx
	name string // device name suffix (smc, nvme), if the probe fetched it
	dev  string // the full device name (290400000.smc), if fetched
	mbox bool   // from mbox_tx
}

var (
	reEvent = regexp.MustCompile(`(\d+\.\d+):\s+(?:godeep_)?(rtkit_tx|rtkit_rx|mbox_tx):\s+(?:\([^)]*\)\s+)?(.*)$`)
	reKV    = regexp.MustCompile(`(\w+)=("[^"]*"|\S+)`)
	reDev   = regexp.MustCompile(`^[0-9a-f]+\.([A-Za-z][\w-]*)$`)
)

func parseLinuxTrace(lines []string) ([]linuxMsg, error) {
	var out []linuxMsg
	for _, l := range lines {
		m := reEvent.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		at, _ := strconv.ParseFloat(m[1], 64)
		msg := linuxMsg{at: at, out: m[2] != "rtkit_rx", mbox: m[2] == "mbox_tx"}
		kv := map[string]string{}
		for _, p := range reKV.FindAllStringSubmatch(m[3], -1) {
			kv[p[1]] = strings.Trim(p[2], `"`)
		}
		data, err1 := strconv.ParseUint(kv["msg"], 0, 64)
		ep, err2 := strconv.ParseUint(kv["ep"], 0, 64)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("malformed trace line (msg=%q ep=%q): %s", kv["msg"], kv["ep"], l)
		}
		msg.data, msg.ep = data, uint8(ep)
		if msg.mbox {
			msg.id = "mbox:" + kv["name"]
			msg.dev = kv["name"]
			out = append(out, msg)
			continue
		}
		msg.id = kv["rtk"]
		if msg.id == "" {
			msg.id = "cl" + kv["cl"]
		}
		for _, k := range []string{"n16", "n8"} { // the probe tries both struct layouts
			if d := reDev.FindStringSubmatch(kv[k]); d != nil {
				msg.name, msg.dev = d[1], kv[k]
				break
			}
		}
		out = append(out, msg)
	}
	return out, nil
}

// resolveMailboxes files each mbox_tx message under the coprocessor its
// mailbox serves (mailboxes: mailbox device -> consumer device, from the
// capture's mailboxes.tsv) and drops an rtkit_tx that the same send's
// mbox_tx also recorded (apple_rtkit_send_message calls apple_mbox_send,
// so a send through the exported function fires both, rtkit_tx first).
// Without the map, a mailbox is named after the device whose rtkit_tx it
// followed; a mailbox never paired that way keeps its own name.
func resolveMailboxes(msgs []linuxMsg, mailboxes map[string]string) []linuxMsg {
	idOf := map[string]string{} // full device name -> rtk id
	for _, m := range msgs {
		if !m.mbox && m.dev != "" {
			idOf[m.dev] = m.id
		}
	}
	drop := map[int]bool{}
	learned := map[string]linuxMsg{} // mailbox -> a paired rtkit_tx
	for i, m := range msgs {
		if !m.mbox {
			continue
		}
		for j := i - 1; j >= 0 && j >= i-16; j-- {
			p := msgs[j]
			if p.out && !p.mbox && !drop[j] && p.ep == m.ep && p.data == m.data {
				drop[j] = true
				if p.name != "" {
					learned[m.dev] = p
				}
				break
			}
		}
	}
	out := make([]linuxMsg, 0, len(msgs)-len(drop))
	for i, m := range msgs {
		if drop[i] {
			continue
		}
		if m.mbox {
			if c, ok := mailboxes[m.dev]; ok {
				if d := reDev.FindStringSubmatch(c); d != nil {
					m.name = d[1]
				}
				if id, ok := idOf[c]; ok {
					m.id = id
				}
			} else if p, ok := learned[m.dev]; ok {
				m.name, m.id = p.name, p.id
			} else if d := reDev.FindStringSubmatch(m.dev); d != nil {
				m.name = d[1] // "mbox": the mailbox, unattributed
			}
		}
		out = append(out, m)
	}
	return out
}

// readMailboxes reads a capture's mailboxes.tsv ("MAILBOX<tab>CONSUMER").
func readMailboxes(dir string) map[string]string {
	mb := map[string]string{}
	for _, l := range readLines(filepath.Join(dir, "mailboxes.tsv")) {
		if f := strings.Fields(l); len(f) == 2 {
			mb[f[0]] = f[1]
		}
	}
	return mb
}

// splitByDevice groups the messages per coprocessor, named by Linux's
// device name suffix (smc, nvme, dcp, dcpext, sio, aop, isp, gpu, ...).
func splitByDevice(msgs []linuxMsg) map[string][]linuxMsg {
	names := map[string]string{} // id -> name
	for _, m := range msgs {
		if m.name != "" {
			names[m.id] = m.name
		}
	}
	// unnamed ids: after the device that sent last before their first
	// message. Only a device that read its own name counts as "last": a
	// guess built on a guess lumped different coprocessors under one name
	// (first Omarchy run, 2026-12-02, when no message carried a name).
	named := map[string]bool{}
	for id := range names {
		named[id] = true
	}
	last := ""
	for _, m := range msgs {
		if named[m.id] {
			if m.out {
				last = names[m.id]
			}
			continue
		}
		if names[m.id] != "" {
			continue // already guessed at its first message
		}
		if last != "" {
			names[m.id] = last + "?" // a guess: marked in the file name
		} else {
			names[m.id] = "unknown-" + strings.TrimPrefix(m.id, "0x")
		}
	}
	out := map[string][]linuxMsg{}
	for _, m := range msgs {
		n := names[m.id]
		out[n] = append(out[n], m)
	}
	return out
}

// godeepFormat writes msgs in asc.Mailbox.Trace's format, times relative
// to the first message.
func godeepFormat(msgs []linuxMsg) string {
	var b strings.Builder
	if len(msgs) == 0 {
		return ""
	}
	t0 := msgs[0].at
	for _, m := range msgs {
		dir := "<"
		if m.out {
			dir = ">"
		}
		d := time.Duration((m.at - t0) * float64(time.Second)).Round(time.Millisecond)
		fmt.Fprintf(&b, "+%v %s ep %#02x %#016x\n", d, dir, m.ep, m.data)
	}
	return b.String()
}

// splitCapture reads a capture's kprobe traces (rtkit-boot.trace from a
// boot, rtkit.trace from trace.sh) and writes DIR/rtkit/NAME.trace (and
// NAME.boot.trace for the boot's). It returns message counts per file.
func splitCapture(dir string) (map[string]int, error) {
	counts := map[string]int{}
	for _, src := range []struct{ file, suffix string }{{"rtkit-boot.trace", ".boot"}, {"rtkit.trace", ""}} {
		lines := readLines(filepath.Join(dir, src.file))
		if lines == nil {
			continue
		}
		msgs, err := parseLinuxTrace(lines)
		if err != nil {
			return nil, err
		}
		byDev := splitByDevice(resolveMailboxes(msgs, readMailboxes(dir)))
		if len(byDev) == 0 {
			continue
		}
		if err := os.MkdirAll(filepath.Join(dir, "rtkit"), 0o755); err != nil {
			return nil, err
		}
		names := make([]string, 0, len(byDev))
		for n := range byDev {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			file := strings.ReplaceAll(n, "?", "-guessed") + src.suffix
			if err := os.WriteFile(filepath.Join(dir, "rtkit", file+".trace"), []byte(godeepFormat(byDev[n])), 0o644); err != nil {
				return nil, err
			}
			counts[file] = len(byDev[n])
		}
	}
	// dynamic-debug event lines (no raw messages), per device
	if ev := rtkitEvents(readLines(filepath.Join(dir, "dmesg.txt"))); len(ev) > 0 {
		os.MkdirAll(filepath.Join(dir, "rtkit"), 0o755)
		for n, lines := range ev {
			os.WriteFile(filepath.Join(dir, "rtkit", n+".events"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
		}
	}
	return counts, nil
}

var reRTKitLog = regexp.MustCompile(`\s([0-9a-f]+\.([A-Za-z][\w-]*)):\s+RTKit:\s*(.*)$`)

// rtkitEvents groups rtkit.c's own log lines ("RTKit: ...", from dynamic
// debug) by device: what a kernel without probe-able functions still says.
func rtkitEvents(lines []string) map[string][]string {
	out := map[string][]string{}
	for _, l := range lines {
		if m := reRTKitLog.FindStringSubmatch(l); m != nil {
			out[m[2]] = append(out[m[2]], l)
		}
	}
	return out
}
