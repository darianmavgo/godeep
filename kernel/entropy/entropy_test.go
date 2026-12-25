package entropy

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"godeep/kernel/fdt"
)

func tree(t *testing.T, seed []byte) *fdt.Node {
	t.Helper()
	var b fdt.Builder
	b.Begin("")
	b.Begin("chosen")
	if seed != nil {
		b.Prop("rng-seed", seed)
	}
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestChosenMixesAndWipes(t *testing.T) {
	seed := bytes.Repeat([]byte{0xab}, 64)
	root := tree(t, seed)
	var got []byte
	n := Chosen(root, func(b []byte) { got = append(got, b...) })
	if n != 64 || !bytes.Equal(got, seed) {
		t.Fatalf("Chosen = %d, mixed %x", n, got)
	}
	if p := root.Find("/chosen").Props["rng-seed"]; !bytes.Equal(p, make([]byte, 64)) {
		t.Fatalf("rng-seed not wiped: %x", p)
	}
	if n := Chosen(tree(t, nil), func([]byte) {}); n != 0 {
		t.Fatalf("no seed: Chosen = %d", n)
	}
	if n := Chosen(nil, func([]byte) {}); n != 0 {
		t.Fatalf("nil tree: Chosen = %d", n)
	}
}

// A counter with no noise must not be credited with entropy.
func TestJitterDeterministicCounterHasNoEntropy(t *testing.T) {
	c := uint64(0)
	_, bits := Jitter(func() uint64 { c += 10; return c })
	if bits != 0 {
		t.Fatalf("constant deltas credited %d bits", bits)
	}
}

// Real timing noise: two runs differ, and the host clock carries entropy.
func TestJitterRealCounter(t *testing.T) {
	now := func() uint64 { return uint64(time.Now().UnixNano()) }
	// Windows moves this clock on every 0.5 ms or so, about as long as all of
	// Jitter takes. A run that no step falls into sees no time pass, and rightly
	// counts 0 bits. The boards time with the CPU's counter, which has no such steps.
	step := ^uint64(0)
	for range 5 {
		a := now()
		b := now()
		for b == a {
			b = now()
		}
		step = min(step, b-a)
	}
	if step > 10_000 {
		t.Skipf("the host's clock moves in steps of %d us, too coarse to time single rounds", step/1000)
	}
	a, bitsA := Jitter(now)
	b, _ := Jitter(now)
	if bytes.Equal(a, b) {
		t.Fatal("two jitter seeds are equal")
	}
	if len(a) != 32 || bitsA <= 0 {
		t.Fatalf("seed %d bytes, %d bits", len(a), bitsA)
	}
}

func TestSeedReport(t *testing.T) {
	c := uint64(0)
	flat := func() uint64 { c += 10; return c }
	var mixed int
	mix := func(b []byte) { mixed += len(b) }
	if r := Seed(0, flat, mix); !strings.HasPrefix(r, "WARNING") || !Weak() {
		t.Fatalf("no sources: %q weak=%v", r, Weak())
	}
	if r := Seed(64, flat, mix); !strings.Contains(r, "64 bytes from the boot loader") || Weak() {
		t.Fatalf("boot-loader seed: %q weak=%v", r, Weak())
	}
	if mixed != 64 { // the two jitter seeds
		t.Fatalf("mixed %d bytes, want 64", mixed)
	}
}

func TestHostOSNotWeak(t *testing.T) {
	HostOS()
	if Weak() || !strings.Contains(Report(), "host OS") {
		t.Fatalf("HostOS: %q weak=%v", Report(), Weak())
	}
}
