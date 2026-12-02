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

// CompareTraces compares a Linux trace with godeep's, in order: the AP's
// messages with MatchMessage (so IOVAs each OS picks don't count), the
// firmware's exactly. It reports the first difference with the messages
// before it; same is true when godeep did everything Linux did.
func CompareTraces(linux, godeep []TraceEvent) (report string, same bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "Linux: %d messages, godeep: %d\n", len(linux), len(godeep))
	n := min(len(linux), len(godeep))
	for i := 0; i < n; i++ {
		l, g := linux[i], godeep[i]
		match := l.Out == g.Out
		if match && l.Out {
			match = MatchMessage(Message{EP: l.EP, Data: l.Data}, Message{EP: g.EP, Data: g.Data})
		} else if match {
			match = l.EP == g.EP && l.Data == g.Data
		}
		if match {
			continue
		}
		fmt.Fprintf(&b, "first difference at message %d:\n", i+1)
		for j := max(0, i-3); j < i; j++ {
			fmt.Fprintf(&b, "  %3d  same    %v\n", j+1, linux[j])
		}
		fmt.Fprintf(&b, "  %3d  Linux   %v\n", i+1, l)
		fmt.Fprintf(&b, "  %3d  godeep  %v\n", i+1, g)
		return b.String(), false
	}
	switch {
	case len(linux) > n:
		fmt.Fprintf(&b, "godeep stopped after message %d; Linux went on with: %v\n", n, linux[n])
		return b.String(), false
	case len(godeep) > n:
		fmt.Fprintf(&b, "the same for all %d of Linux's messages; godeep sent %d more\n", n, len(godeep)-n)
		return b.String(), true
	}
	fmt.Fprintf(&b, "the same: all %d messages\n", n)
	return b.String(), true
}
