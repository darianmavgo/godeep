package sqlraw

import (
	"testing"
)

func TestLayout(t *testing.T) {
	for _, c := range []struct {
		size uint64
		wal  uint64
	}{
		{64 << 20, 16 << 20},  // small: a quarter
		{256 << 20, 64 << 20}, // under 512 MiB: a quarter
		{1 << 30, 128 << 20},  // an eighth, at least 128 MiB
		{4 << 30, 512 << 20},  // an eighth
		{64 << 30, 1 << 30},   // at most 1 GiB
		{64<<20 + 5000, 16 << 20},
	} {
		s, err := Layout(c.size, 4096, "x")
		if err != nil {
			t.Fatal(err)
		}
		if s.WALCapacity != c.wal {
			t.Errorf("%d bytes: WAL %d, want %d", c.size, s.WALCapacity, c.wal)
		}
		if s.DBOffset != 0x8000 || s.DBOffset%Align != 0 || s.WALOffset%Align != 0 || s.WALCapacity%Align != 0 {
			t.Errorf("%d bytes: unaligned %+v", c.size, s)
		}
		if s.DBOffset+s.DBCapacity != s.WALOffset || s.WALOffset+s.WALCapacity > c.size {
			t.Errorf("%d bytes: regions %+v", c.size, s)
		}
		if err := s.check(); err != nil {
			t.Errorf("%d bytes: %v", c.size, err)
		}
	}
	if _, err := Layout(1<<20, 4096, ""); err == nil {
		t.Error("1 MiB device accepted")
	}
	if _, err := Layout(64<<20, 4096, string(make([]byte, 65))); err == nil {
		t.Error("long label accepted")
	}
}

func TestSuperblockRoundTrip(t *testing.T) {
	s, _ := Layout(64<<20, 4096, "GODEEPSQL")
	s.Generation, s.DBLength, s.WALLength = 7, 3*Align, 12345
	got, err := unmarshal(s.marshal())
	if err != nil || got != s {
		t.Fatalf("got %+v, %v; want %+v", got, err, s)
	}
	b := s.marshal()
	b[40] ^= 1 // DBLength
	if _, err := unmarshal(b); err == nil {
		t.Fatal("corrupt superblock accepted")
	}
	if label, ok := Probe(append(s.marshal(), make([]byte, 32<<10)...)); !ok || label != "GODEEPSQL" {
		t.Fatalf("probe: %q %v", label, ok)
	}
	if _, ok := Probe(make([]byte, 32<<10)); ok {
		t.Fatal("probe of zeros")
	}
}
