package smc

import (
	"testing"

	"godeep/kernel/rtkit"
)

// Messages from Linux's SMC boot trace on this Mac (testdata/linuxref/
// 20261202-194653-boottrace/rtkit/smc.boot.trace), in order.
func TestDescriber(t *testing.T) {
	d := NewDescriber()
	for _, c := range []struct {
		out  bool
		v    uint64
		want string
	}{
		{true, 0x0000000000000017, "INIT"},
		{false, 0x0000000291e6a000, "INIT reply: shared buffer at 0x291e6a000"},
		{true, 0x234b455900041010, "read key '#KEY', 4 bytes (id 1)"},
		{false, 0x0408000000041000, "reply (id 1) result 0x0, 4 bytes, bytes 00 00 08 04"} /* 0x804 = 2052 keys; Linux asks for index 2051 last */, {true, 0x4d534c4400011010, "read key 'MSLD', 1 bytes (id 1)"},
		{false, 0x0000000100011000, "reply (id 1) result 0x0, 1 bytes, bytes 01"},
		{true, 0x4e54415000012011, "write key 'NTAP', 1 bytes (id 2)"},
		{false, 0x0000000000002000, "reply (id 2) result 0x0, 0 bytes"},
		{true, 0x0000000000003012, "key at index 0 (id 3)"},
		{false, 0x59454b2300003000, "reply (id 3): key '#KEY'"},
		{true, 0x0000080300004012, "key at index 2051 (id 4)"},
		{false, 0x7050537a00004000, "reply (id 4): key 'zSPp'"},
		{false, 0x0000000500000018, "notification 0x00000005"},
		{false, 0x0000000000005084, "reply (id 5) result 0x84, 0 bytes (error)"},
	} {
		if got := d(rtkit.TraceEvent{Out: c.out, EP: Endpoint, Data: c.v}); got != c.want {
			t.Errorf("%#016x: %q, want %q", c.v, got, c.want)
		}
	}
	if got := d(rtkit.TraceEvent{EP: 0x21, Data: 1}); got != "" {
		t.Errorf("another endpoint described: %q", got)
	}
}
