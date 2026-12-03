package rtkit

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseTrace(t *testing.T) {
	ev, err := ParseTrace(strings.NewReader("[ 1.2] smc: mbox +0s < ep 0x00 0x00100000000c000b\nnoise\n+1ms > ep 0x20 0x0000000000000005\n"))
	if err != nil || len(ev) != 2 || ev[0].Out || !ev[1].Out || ev[1].EP != 0x20 || ev[0].Data != 0x00100000000c000b {
		t.Fatalf("%v %v", ev, err)
	}
	if _, err := ParseTrace(strings.NewReader("+0s > ep 0x00 zz\n")); err == nil {
		t.Fatal("malformed line accepted")
	}
}

func TestMatchMessage(t *testing.T) {
	m := func(ep uint8, d uint64) Message { return Message{EP: ep, Data: d} }
	for _, c := range []struct {
		want, got Message
		ok        bool
	}{
		{m(0, 8<<52|1<<32|1<<51), m(0, 8<<52|1<<32|1<<51), true},
		{m(0, 8<<52|0<<32|1), m(0, 8<<52|0<<32|1|1<<51), false},          // LAST on a non-final page
		{m(1, 1<<52|4<<44|0x1234000), m(1, 1<<52|4<<44|0x9999000), true}, // buffer: any IOVA
		{m(1, 1<<52|4<<44), m(1, 1<<52|8<<44), false},                    // different size
		{m(0, 6<<52|0x220), m(0, 6<<52|0x20), false},
		{m(0x20, 5), m(0x21, 5), false},
	} {
		if got := MatchMessage(c.want, c.got); got != c.ok {
			t.Errorf("MatchMessage(%#x, %#x) = %v", c.want.Data, c.got.Data, got)
		}
	}
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		e    TraceEvent
		want string
	}{
		{TraceEvent{EP: 0, Data: 0x00100000000c000b}, "HELLO, versions 11-12"},
		{TraceEvent{Out: true, EP: 0, Data: 0x00200000000c000c}, "HELLO reply, versions 12-12"},
		{TraceEvent{EP: 0, Data: 0x008000000000001f}, "endpoint map page 0: 0x00 0x01 0x02 0x03 0x04"},
		{TraceEvent{EP: 0, Data: 0x0088000100000001}, "endpoint map page 1: 0x20, last page"},
		{TraceEvent{Out: true, EP: 0, Data: 0x0080000000000001}, "endpoint map reply, page 0 MORE"},
		{TraceEvent{Out: true, EP: 0, Data: 0x0088000100000000}, "endpoint map reply, page 1 LAST"},
		{TraceEvent{Out: true, EP: 0, Data: 0x0050000400000002}, "start endpoint 0x04"},
		{TraceEvent{Out: true, EP: 0, Data: 0x0060000000000220}, "set IOP power 0x220 (init)"},
		{TraceEvent{EP: 0, Data: 0x0070000000000020}, "IOP power is 0x20 (on)"},
		{TraceEvent{EP: 0, Data: 0x00b0000000000020}, "AP power ack 0x20 (on)"},
		{TraceEvent{EP: 1, Data: 0x0010400291e60000}, "buffer request: 0x4000 bytes at 0x291e60000"},
		{TraceEvent{Out: true, EP: 4, Data: 0x0010100291e68000}, "buffer reply: 0x1000 bytes at 0x291e68000 (WRONG: the firmware supplied this buffer; Linux replies to none of those)"},
		{TraceEvent{EP: 2, Data: 0x0080000060000020}, "syslog init: 32 entries of 96 bytes"},
		{TraceEvent{EP: 4, Data: 0x0080000000000000}, "IOReport 0x8 (the AP must echo it: Linux apple_rtkit_ioreport_rx)"},
		{TraceEvent{Out: true, EP: 4, Data: 0x00c0000000000000}, "IOReport 0xc echoed"},
		{TraceEvent{EP: 0, Data: 0x00f0000000000000}, "management type 0xf"},
		{TraceEvent{EP: 0x20, Data: 0x17}, ""},
	} {
		if got := Describe(c.e); got != c.want {
			t.Errorf("Describe(%v) = %q, want %q", c.e, got, c.want)
		}
	}
}

// The SMC's stall under gosmc on Omarchy (2026-12-02, run 1): the firmware
// sent one IOReport 0x8 that godeep didn't echo, then nothing. Linux's
// side as its pre-2026-12-03 capture recorded it: firmware messages only on
// the system endpoints.
func TestCompareTracesStall(t *testing.T) {
	linux := mustParse(t, `< ep 0x00 0x00100000000c000b
< ep 0x00 0x008000000000001f
< ep 0x00 0x0088000100000001
< ep 0x01 0x0010400291e60000
< ep 0x04 0x0010100291e68000
< ep 0x04 0x00c0000000000000
< ep 0x04 0x0080000000000000
< ep 0x04 0x0080000000000000
< ep 0x00 0x0070000000000020
> ep 0x20 0x0000000000000017
< ep 0x20 0x0000000291e6a000`)
	godeep := mustParse(t, `> ep 0x00 0x0060000000000220
< ep 0x00 0x00100000000c000b
> ep 0x00 0x00200000000c000c
< ep 0x00 0x008000000000001f
> ep 0x00 0x0080000000000001
< ep 0x00 0x0088000100000001
> ep 0x00 0x0088000100000000
< ep 0x01 0x0010400291e60000
< ep 0x04 0x0010100291e68000
< ep 0x04 0x00c0000000000000
< ep 0x04 0x0080000000000000
> ep 0x01 0x0010400291e60000
> ep 0x04 0x0010100291e68000`)
	out, same := CompareTraces(linux, godeep, nil)
	if same {
		t.Fatalf("a stall reported as the same:\n%s", out)
	}
	for _, want := range []string{
		"no AP messages on endpoint 0x00 0x01 0x04",
		"godeep's 6 there are not compared",
		"ep 0x00 (management): godeep stopped after 3 of Linux's 4 messages",
		"IOP power is 0x20 (on)",
		"ep 0x04 (ioreport): godeep stopped after 3 of Linux's 4 messages",
		"ep 0x20: godeep has none of Linux's 2 messages",
		"went quiet after 7 of Linux's 10 firmware messages",
		"   11  fw      < ep 0x04 0x0080000000000000  IOReport 0x8",
		"   13  godeep  > ep 0x04 0x0010100291e68000  buffer reply",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}

// Endpoints are separate conversations: the same messages interleaved
// differently across endpoints are the same; within one they aren't.
func TestCompareTracesPerEndpoint(t *testing.T) {
	a := mustParse(t, "< ep 0x01 0x1\n< ep 0x02 0x2\n> ep 0x20 0x5\n< ep 0x20 0x6\n")
	b := mustParse(t, "> ep 0x20 0x5\n< ep 0x02 0x2\n< ep 0x20 0x6\n< ep 0x01 0x1\n")
	if out, same := CompareTraces(a, b, nil); !same || !strings.Contains(out, "the same: all 4") {
		t.Fatalf("reordered across endpoints:\n%s", out)
	}
	c := mustParse(t, "< ep 0x01 0x1\n< ep 0x02 0x2\n< ep 0x20 0x6\n> ep 0x20 0x5\n")
	if out, same := CompareTraces(a, c, nil); same || !strings.Contains(out, "ep 0x20: first difference at message 1") {
		t.Fatalf("reordered within an endpoint:\n%s", out)
	}
	// with Linux's AP messages recorded, godeep's are compared, IOVAs aside
	d := mustParse(t, "< ep 0x04 0x0010100291e68000\n> ep 0x04 0x0010100291e68000\n")
	e := mustParse(t, "< ep 0x04 0x0010100291e68000\n> ep 0x04 0x0010100000aaa000\n")
	if out, same := CompareTraces(d, e, nil); !same || strings.Contains(out, "not compared") {
		t.Fatalf("buffer reply with another IOVA:\n%s", out)
	}
	// godeep on an endpoint Linux never used is a difference
	f := mustParse(t, "< ep 0x04 0x0010100291e68000\n> ep 0x04 0x0010100291e68000\n> ep 0x03 0x1\n")
	if out, same := CompareTraces(d, f, nil); same || !strings.Contains(out, "ep 0x03 (debug): only godeep used it") {
		t.Fatalf("extra endpoint:\n%s", out)
	}
	if out, same := CompareTraces(d, nil, nil); same || !strings.Contains(out, "the firmware sent godeep nothing") {
		t.Fatalf("empty godeep trace:\n%s", out)
	}
}

// An app describer is made per trace and sees every message in order.
func TestCompareTracesAppDescriber(t *testing.T) {
	a := mustParse(t, "> ep 0x20 0x1\n< ep 0x20 0x2\n")
	b := mustParse(t, "> ep 0x20 0x1\n< ep 0x20 0x3\n")
	newApp := func() AppDescriber {
		n := 0
		return func(e TraceEvent) string { n++; return fmt.Sprintf("app msg %d", n) }
	}
	out, _ := CompareTraces(a, b, newApp)
	if !strings.Contains(out, "    1  same    > ep 0x20 0x0000000000000001  app msg 1") || !strings.Contains(out, "godeep  < ep 0x20 0x0000000000000003  app msg 2") {
		t.Fatalf("describer:\n%s", out)
	}
}

func mustParse(t *testing.T, s string) []TraceEvent {
	t.Helper()
	ev, err := ParseTrace(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return ev
}
