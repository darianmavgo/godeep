package rtkit

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Mailbox traces: drivers/apple/asc's Mailbox.Trace and godeep.rtkittrace
// write them, tools/linuxref converts Linux's into the same format and
// diffs the two (docs/mac/UseOmarchy.md).

// TraceEvent is one recorded mailbox message: Out is AP to coprocessor.
type TraceEvent struct {
	Out  bool
	EP   uint8
	Data uint64
}

func (e TraceEvent) String() string {
	dir := "<"
	if e.Out {
		dir = ">"
	}
	return fmt.Sprintf("%s ep %#02x %#016x", dir, e.EP, e.Data)
}

// ParseTrace reads a mailbox trace in asc.Mailbox.Trace's format, one
// message per line ("+12ms > ep 0x00 0x0020000000000000"), with anything
// before it ignored (a kernel log prefix, a device name). tools/linuxref
// writes Linux's traces in the same format. Other lines are skipped.
func ParseTrace(r io.Reader) ([]TraceEvent, error) {
	var out []TraceEvent
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		e, ok, err := parseLine(sc.Text())
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, e)
		}
	}
	return out, sc.Err()
}

func parseLine(line string) (TraceEvent, bool, error) {
	f := strings.Fields(line)
	for i := 0; i+3 < len(f); i++ {
		if (f[i] != ">" && f[i] != "<") || f[i+1] != "ep" {
			continue
		}
		ep, err1 := strconv.ParseUint(f[i+2], 0, 8)
		data, err2 := strconv.ParseUint(f[i+3], 0, 64)
		if err1 != nil || err2 != nil {
			return TraceEvent{}, false, fmt.Errorf("rtkit: bad trace line %q", line)
		}
		return TraceEvent{Out: f[i] == ">", EP: uint8(ep), Data: data}, true, nil
	}
	return TraceEvent{}, false, nil
}

// MatchMessage compares two AP messages the way RTKit defines them
// (proto.go; Linux rtkit.c): management messages by type and
// the fields that matter (HELLO reply versions, endpoint-map base and
// MORE/LAST, the started endpoint, power states); buffer replies on system
// endpoints by type and size, not the IOVA, which each OS picks; anything
// else exactly.
func MatchMessage(want, got Message) bool {
	if want.EP != got.EP {
		return false
	}
	w, g := want.Data, got.Data
	switch {
	case want.EP == EPManagement:
		if field(w, 59, 52) != field(g, 59, 52) {
			return false
		}
		switch field(w, 59, 52) {
		case 8: // endpoint map reply: base, MORE, LAST
			return field(w, 34, 32) == field(g, 34, 32) && w&1 == g&1 && field(w, 51, 51) == field(g, 51, 51)
		case 5: // start endpoint
			return field(w, 39, 32) == field(g, 39, 32) && field(w, 1, 1) == field(g, 1, 1)
		case 6, 0xb: // IOP / AP power state
			return field(w, 15, 0) == field(g, 15, 0)
		}
		return w == g
	case want.EP == EPOSLog:
		return field(w, 63, 56) == field(g, 63, 56) && field(w, 55, 36) == field(g, 55, 36)
	case want.EP < EPAppFirst:
		if field(w, 59, 52) != field(g, 59, 52) {
			return false
		}
		if field(w, 59, 52) == 1 { // buffer: same size, any IOVA
			return field(w, 51, 44) == field(g, 51, 44)
		}
		return w == g
	}
	return w == g
}

// CompareTraces compares a Linux trace with godeep's, endpoint by
// endpoint: each endpoint is its own conversation, so the order of
// messages *between* endpoints (which depends on timing) doesn't count,
// the order within one does. The AP's messages are compared with
// MatchMessage (so IOVAs each OS picks don't count), the firmware's
// exactly. Every message shown is described in words (Describe; newApp,
// which may be nil, makes a describer for the coprocessor's own endpoints,
// one per trace).
//
// Linux traces recorded with tools/omarchy before 2026-12-03 have no AP
// messages on the system endpoints: Linux sends those from functions the
// compiler inlined (apple_rtkit_management_send, the IOReport echo), which
// the apple_rtkit_send_message probe never sees. On a system endpoint where
// Linux's trace has firmware messages but no AP ones, godeep's AP messages
// aren't compared, and the report says so.
//
// When godeep's firmware went quiet before Linux's did, the report ends
// with the firmware's last message to godeep and what godeep sent after
// it: the reply the firmware is most likely waiting for is missing there.
// same is true when godeep did everything Linux did.
func CompareTraces(linux, godeep []TraceEvent, newApp func() AppDescriber) (report string, same bool) {
	var la, ga AppDescriber
	if newApp != nil {
		la, ga = newApp(), newApp()
	}
	ld, gd := DescribeTrace(linux, la), DescribeTrace(godeep, ga)
	var b strings.Builder
	fmt.Fprintf(&b, "Linux: %d messages, godeep: %d\n", len(linux), len(godeep))

	seen, linuxOut := map[uint8]bool{}, map[uint8]bool{}
	for _, e := range linux {
		seen[e.EP] = true
		if e.Out {
			linuxOut[e.EP] = true
		}
	}
	type lists struct{ l, g []int }
	per := map[uint8]*lists{}
	var order []uint8
	at := func(ep uint8) *lists {
		if per[ep] == nil {
			per[ep] = &lists{}
			order = append(order, ep)
		}
		return per[ep]
	}
	for i, e := range linux {
		at(e.EP).l = append(at(e.EP).l, i)
	}
	blind := map[uint8]int{}
	for i, e := range godeep {
		if e.Out && e.EP < EPAppFirst && seen[e.EP] && !linuxOut[e.EP] {
			blind[e.EP]++
			continue
		}
		at(e.EP).g = append(at(e.EP).g, i)
	}
	if len(blind) > 0 {
		var eps []string
		n := 0
		for _, ep := range order {
			if blind[ep] > 0 {
				eps = append(eps, fmt.Sprintf("%#02x", ep))
				n += blind[ep]
			}
		}
		fmt.Fprintf(&b, "Linux's trace has no AP messages on endpoint %s (its probe missed them: a capture from before 2026-12-03?); godeep's %d there are not compared\n", strings.Join(eps, " "), n)
	}

	line := func(k int, who string, e TraceEvent, d string) {
		if d != "" {
			d = "  " + d
		}
		fmt.Fprintf(&b, "  %3d  %-6s  %v%s\n", k+1, who, e, d)
	}
	same = true
	for _, ep := range order {
		x := per[ep]
		label := fmt.Sprintf("ep %#02x", ep)
		if n := EndpointName(ep); n != "" {
			label += " (" + n + ")"
		}
		n := min(len(x.l), len(x.g))
		diff := -1
		for k := 0; k < n; k++ {
			if !eventsMatch(linux[x.l[k]], godeep[x.g[k]]) {
				diff = k
				break
			}
		}
		context := func(upto int) {
			for k := max(0, upto-3); k < upto; k++ {
				line(k, "same", linux[x.l[k]], ld[x.l[k]])
			}
		}
		switch {
		case diff >= 0:
			same = false
			fmt.Fprintf(&b, "%s: first difference at message %d:\n", label, diff+1)
			context(diff)
			line(diff, "Linux", linux[x.l[diff]], ld[x.l[diff]])
			line(diff, "godeep", godeep[x.g[diff]], gd[x.g[diff]])
		case len(x.l) > n && n == 0:
			same = false
			fmt.Fprintf(&b, "%s: godeep has none of Linux's %d messages; Linux's first:\n", label, len(x.l))
			line(0, "Linux", linux[x.l[0]], ld[x.l[0]])
		case len(x.l) > n:
			same = false
			fmt.Fprintf(&b, "%s: godeep stopped after %d of Linux's %d messages; Linux went on with:\n", label, n, len(x.l))
			context(n)
			line(n, "Linux", linux[x.l[n]], ld[x.l[n]])
		case len(x.l) == 0:
			same = false
			fmt.Fprintf(&b, "%s: only godeep used it (%d messages); its first:\n", label, len(x.g))
			line(0, "godeep", godeep[x.g[0]], gd[x.g[0]])
		case len(x.g) > n:
			fmt.Fprintf(&b, "%s: the same for all %d of Linux's messages; godeep sent %d more\n", label, n, len(x.g)-n)
		default:
			fmt.Fprintf(&b, "%s: the same, all %d messages\n", label, n)
		}
	}

	// Where the firmware went quiet.
	lrx, grx, last := 0, 0, -1
	for _, e := range linux {
		if !e.Out {
			lrx++
		}
	}
	for i, e := range godeep {
		if !e.Out {
			grx++
			last = i
		}
	}
	switch {
	case lrx > grx && last < 0:
		fmt.Fprintf(&b, "the firmware sent godeep nothing (Linux got %d messages)\n", lrx)
	case lrx > grx:
		fmt.Fprintf(&b, "the firmware went quiet after %d of Linux's %d firmware messages. Its last to godeep (message %d of godeep's):\n", grx, lrx, last+1)
		line(last, "fw", godeep[last], gd[last])
		if last == len(godeep)-1 {
			fmt.Fprintf(&b, "godeep sent nothing after it\n")
		} else {
			fmt.Fprintf(&b, "godeep sent after it:\n")
			for i := last + 1; i < len(godeep) && i < last+9; i++ {
				line(i, "godeep", godeep[i], gd[i])
			}
		}
	}
	if same {
		fmt.Fprintf(&b, "the same: all %d messages\n", len(linux))
	}
	return b.String(), same
}

func eventsMatch(l, g TraceEvent) bool {
	if l.Out != g.Out {
		return false
	}
	if l.Out {
		return MatchMessage(Message{EP: l.EP, Data: l.Data}, Message{EP: g.EP, Data: g.Data})
	}
	return l.EP == g.EP && l.Data == g.Data
}
