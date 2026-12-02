package sqlraw

import (
	"bytes"
	"context"
	"math/rand/v2"
	"testing"

	"godeep/kernel/block"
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

// Generations alternate slots A and B, and Open takes the newest valid one,
// falling back to the other when the newest is torn.
func TestSlotsAlternate(t *testing.T) {
	ctx := context.Background()
	m := block.NewMem(4096, (64<<20)/4096)
	d, err := Format(ctx, m, "a")
	if err != nil {
		t.Fatal(err)
	}
	gen := func() (a, b uint64) {
		raw := m.Bytes()
		sa, _ := unmarshal(raw[slotA : slotA+sbBytes])
		sb, _ := unmarshal(raw[slotB : slotB+sbBytes])
		return sa.Generation, sb.Generation
	}
	if a, b := gen(); a != 1 || b != 0 {
		t.Fatalf("after format: A %d B %d", a, b)
	}
	for i := 2; i <= 5; i++ {
		d.setLength(regDB, uint64(i)*Align)
		if err := d.sync(); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := gen(); a != 5 || b != 4 {
		t.Fatalf("after 4 syncs: A %d B %d", a, b)
	}
	d.Close()
	o, err := Open(ctx, m)
	if err != nil || o.Superblock().Generation != 5 || o.Superblock().DBLength != 5*Align {
		t.Fatalf("open: %+v %v", o.Superblock(), err)
	}
	o.Close()
	// tear slot A (generation 5): B (4) is used
	raw := m.Bytes()
	raw[slotA+100] ^= 0xff
	m.WriteBlocks(ctx, 0, raw[:4096])
	o, err = Open(ctx, m)
	if err != nil || o.Superblock().Generation != 4 {
		t.Fatalf("open after a torn slot: %+v %v", o.Superblock(), err)
	}
	o.Close()
	if m.Flushes == 0 {
		t.Error("sync never flushed the device")
	}
}

func TestStoreUnaligned(t *testing.T) {
	ctx := context.Background()
	m := block.NewMem(4096, 64)
	st := newStore(ctx, m)
	ref := make([]byte, 64*4096)
	r := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		off := r.IntN(len(ref) - 20000)
		p := make([]byte, r.IntN(20000)+1)
		for i := range p {
			p[i] = byte(r.Uint32())
		}
		if err := st.writeAt(p, uint64(off)); err != nil {
			t.Fatal(err)
		}
		copy(ref[off:], p)
		got := make([]byte, r.IntN(9000)+1)
		roff := r.IntN(len(ref) - len(got))
		if err := st.readAt(got, uint64(roff)); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, ref[roff:roff+len(got)]) {
			t.Fatalf("read at %d differs before flush", roff)
		}
	}
	if err := st.flush(); err != nil {
		t.Fatal(err)
	}
	if len(st.staged) != 0 {
		t.Fatalf("%d blocks still staged", len(st.staged))
	}
	if !bytes.Equal(m.Bytes(), ref) {
		t.Fatal("device differs after flush")
	}
}
