package cpufreq

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"
	"time"

	"godeep/assets/dtb"
	"godeep/kernel/fdt"
)

func TestClusters(t *testing.T) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := ClustersFromFDT(root)
	if err != nil || len(cs) != 3 {
		t.Fatal(cs, err)
	}
	for i, want := range []struct {
		name  string
		base  uint64
		level uint32
		hz    uint64
	}{{"E", 0x210e20000, 5, 2064e6}, {"P", 0x211e20000, 12, 3036e6}, {"P", 0x212e20000, 12, 3036e6}} {
		c := cs[i]
		if top := c.Steps[len(c.Steps)-1]; c.Name != want.name || c.Base != want.base || top.Level != want.level || top.Hz != want.hz {
			t.Errorf("%+v", c)
		}
	}
}

func TestCommand(t *testing.T) {
	if v := command(0xdead_0040_0000_7007, 12); v != 0xdead_0040_0200_c00c {
		t.Errorf("%#x", v)
	}
}

func TestBusy(t *testing.T) {
	ms := func(v ...int) (d []time.Duration) {
		for _, x := range v {
			d = append(d, time.Duration(x)*time.Millisecond)
		}
		return
	}
	if b := busy(ms(0, 100, 50), ms(10, 110, 55), 10*time.Millisecond); math.Abs(b-0.5) > 1e-9 {
		t.Error(b)
	}
	// Idle times can run ahead or back a little, and cores can come up.
	if b := busy(ms(0, 100), ms(20, 90, 5), 10*time.Millisecond); b != 1 {
		t.Error(b)
	}
}

func TestGovernor(t *testing.T) {
	var g governor
	t0 := time.Unix(1000, 0)
	for i, s := range []struct {
		ms         int
		load, temp float64
		fast       bool
	}{
		{0, 0.1, 40, false},
		{25, 0.7, 40, true},
		{50, 0.0, 40, true}, // holds
		{500, 0.0, 40, true},
		{525, 0.0, 40, false},
		{550, 2, 94, true},
		{575, 9, 95, false}, // hot
		{600, 9, 90, false},
		{625, 9, 84, true},
		{650, 9, math.NaN(), false}, // can't tell
		{675, 9, 50, true},
	} {
		if fast := g.step(t0.Add(time.Duration(s.ms)*time.Millisecond), s.load, s.temp); fast != s.fast {
			t.Errorf("%d: %+v", i, s)
		}
	}
}

func TestChase(t *testing.T) {
	b := chase(make([]byte, 64<<10))
	at, n := uint32(0), 0
	for {
		at = binary.LittleEndian.Uint32(b[at:])
		if n++; at == 0 || n > 512 {
			break
		}
	}
	if n != 512 {
		t.Errorf("a ring of %d lines", n)
	}
}

func BenchmarkMemory(b *testing.B) {
	src, dst := make([]byte, 64<<20), make([]byte, 64<<20)
	for i := range src {
		src[i] = byte(i)
	}
	if runtime.NumCPU() == 1 { // taskset: one core
		b.Log(oneCore(dst, src))
		return
	}
	b.Log(memorySpeeds(dst, src))
}
