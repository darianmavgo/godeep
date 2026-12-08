package rtkit

import "testing"

func TestSyslogEntry(t *testing.T) {
	const entries, size = 4, 128
	buf := make([]byte, entries*(0x20+size))
	put := func(idx int, ctx, msg string) {
		off := idx*(0x20+size) + 8
		copy(buf[off:off+syslogContext], ctx)
		copy(buf[off+syslogContext:], msg)
	}
	put(0, "ap_link.c:299", "shared memory dva: 0xfbe00000\n")
	put(2, "a-context-that-is-much-too-long-for-24", "x")
	put(3, "", "no context")
	for _, c := range []struct {
		idx  int
		want string
		ok   bool
	}{
		{0, "ap_link.c:299: shared memory dva: 0xfbe00000", true},
		{1, "", true},
		{2, "a-context-that-is-much-: x", true}, // context is 23 bytes at most
		{3, "no context", true},
		{4, "", false}, // past the buffer
		{-1, "", false},
	} {
		got, ok := syslogEntry(buf, c.idx, entries, size)
		if got != c.want || ok != c.ok {
			t.Errorf("entry %d = %q, %v; want %q, %v", c.idx, got, ok, c.want, c.ok)
		}
	}
	if _, ok := syslogEntry(buf, 0, entries, 0); ok {
		t.Error("zero message size accepted")
	}
}
