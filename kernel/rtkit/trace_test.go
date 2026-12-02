package rtkit

import (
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
