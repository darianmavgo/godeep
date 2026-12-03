package rtkit

import (
	"fmt"
	"strings"
)

// Describing mailbox messages in words, for traces and rtkitdiff. The
// decoding follows proto.go (Linux rtkit.c); it reads a recorded message,
// it doesn't drive anything.

// AppDescriber names the messages on a coprocessor's own endpoints
// (>= EPAppFirst), or returns "" for ones it doesn't know. It is called
// once per message, in trace order, so it may keep state (a reply's
// meaning can depend on the command before it). drivers/apple/smc has one.
type AppDescriber func(TraceEvent) string

// EndpointName is the RTKit name of a system endpoint, or "" for the
// coprocessor's own ones.
func EndpointName(ep uint8) string {
	switch ep {
	case EPManagement:
		return "management"
	case EPCrashlog:
		return "crashlog"
	case EPSyslog:
		return "syslog"
	case EPDebug:
		return "debug"
	case EPIOReport:
		return "ioreport"
	case EPOSLog:
		return "oslog"
	case EPTraceKit:
		return "tracekit"
	}
	return ""
}

// Describe says what one message means. Unknown types are given as
// "type 0x..", never guessed.
func Describe(e TraceEvent) string {
	v := e.Data
	t := msgType(v)
	switch {
	case e.EP == EPManagement:
		return describeMgmt(e.Out, t, v)
	case e.EP == EPOSLog:
		switch field(v, 63, 56) {
		case 1:
			return fmt.Sprintf("oslog init, buffer %#x", field(v, 55, 0))
		case 3:
			return "oslog ack"
		}
		return fmt.Sprintf("oslog type %#x", field(v, 63, 56))
	case e.EP < EPAppFirst:
		if t == bufferRequest {
			pages, iova := bufferFields(v)
			what := "buffer request"
			if e.Out {
				what = "buffer reply"
			}
			d := fmt.Sprintf("%s: %#x bytes at %#x", what, pages<<12, iova)
			if e.Out && iova != 0 {
				d += " (WRONG: the firmware supplied this buffer; Linux replies to none of those)"
			}
			return d
		}
		switch {
		case e.EP == EPCrashlog && t == 2:
			return "CRASHED (the firmware crashed; crashlog in the buffer)"
		case e.EP == EPSyslog && t == syslogInit:
			return fmt.Sprintf("syslog init: %d entries of %d bytes", field(v, 7, 0), field(v, 31, 24))
		case e.EP == EPSyslog && t == syslogLog:
			if e.Out {
				return fmt.Sprintf("syslog entry %d acked", field(v, 7, 0))
			}
			return fmt.Sprintf("syslog entry %d", field(v, 7, 0))
		case e.EP == EPIOReport && (t == ioreportAck1 || t == ioreportAck2):
			if e.Out {
				return fmt.Sprintf("IOReport %#x echoed", t)
			}
			return fmt.Sprintf("IOReport %#x (the AP must echo it: Linux apple_rtkit_ioreport_rx)", t)
		}
		return fmt.Sprintf("%s type %#x", EndpointName(e.EP), t)
	}
	return ""
}

func describeMgmt(out bool, t, v uint64) string {
	switch {
	case !out && t == mgmtHello:
		lo, hi := helloVersions(v)
		return fmt.Sprintf("HELLO, versions %d-%d", lo, hi)
	case out && t == mgmtHelloReply:
		lo, hi := helloVersions(v)
		return fmt.Sprintf("HELLO reply, versions %d-%d", lo, hi)
	case !out && t == mgmtEPMap:
		base, bitmap, last := epmapFields(v)
		s := fmt.Sprintf("endpoint map page %d: %s", base, epList(base, bitmap))
		if last {
			s += ", last page"
		}
		return s
	case out && t == mgmtEPMap:
		var flags []string
		if v&1 != 0 {
			flags = append(flags, "MORE")
		}
		if field(v, 51, 51) == 1 {
			flags = append(flags, "LAST")
		}
		return fmt.Sprintf("endpoint map reply, page %d %s", field(v, 34, 32), strings.Join(flags, "+"))
	case out && t == mgmtStartEP:
		return fmt.Sprintf("start endpoint %#02x", field(v, 39, 32))
	case out && t == mgmtSetIOPPwrState:
		return "set IOP power " + pwrName(field(v, 15, 0))
	case !out && t == mgmtIOPPwrStateAck:
		return "IOP power is " + pwrName(field(v, 15, 0))
	case out && t == mgmtSetAPPwrState:
		return "set AP power " + pwrName(field(v, 15, 0))
	case !out && t == mgmtSetAPPwrState:
		return "AP power ack " + pwrName(field(v, 15, 0))
	}
	return fmt.Sprintf("management type %#x", t)
}

func pwrName(s uint64) string {
	switch s {
	case PwrOff:
		return "0x0 (off)"
	case PwrSleep:
		return "0x1 (sleep)"
	case PwrQuiesced:
		return "0x10 (quiesced)"
	case PwrOn:
		return "0x20 (on)"
	case PwrInit:
		return "0x220 (init)"
	}
	return fmt.Sprintf("%#x", s)
}

func epList(base int, bitmap uint32) string {
	var eps []string
	for i := 0; i < 32; i++ {
		if bitmap&(1<<i) != 0 {
			eps = append(eps, fmt.Sprintf("%#02x", base*32+i))
		}
	}
	if len(eps) == 0 {
		return "none"
	}
	return strings.Join(eps, " ")
}

// DescribeTrace describes every message of a trace, in order; app (may
// be nil) names the coprocessor's own messages.
func DescribeTrace(ev []TraceEvent, app AppDescriber) []string {
	out := make([]string, len(ev))
	for i, e := range ev {
		if e.EP >= EPAppFirst {
			if app != nil {
				out[i] = app(e)
			}
			continue
		}
		out[i] = Describe(e)
	}
	return out
}
