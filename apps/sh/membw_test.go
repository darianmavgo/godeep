package sh

import (
	"bytes"
	"strings"
	"testing"
)

func TestMemBWCopyVariants(t *testing.T) {
	src := make([]byte, 4096)
	for i := range src {
		src[i] = byte(i*13 + 7)
	}
	dst64 := make([]byte, len(src))
	memBWCopy64(dst64, src)
	if !bytes.Equal(dst64, src) {
		t.Fatal("memBWCopy64 output mismatch")
	}
	dst128 := make([]byte, len(src))
	memBWCopy128(dst128, src)
	if !bytes.Equal(dst128, src) {
		t.Fatal("memBWCopy128 output mismatch")
	}
	got := formatCopyDiag("P-core", copyDiag{
		core: 2, copyStd: 11.5, copyOff128: 22.0, copyUnroll: 19.5, copyAlign: 24.0,
		regs: "SCTLR=0x30d01805 TCR=0x20080b511 MAIR=0x44ff00 HID5=0x1234",
	})
	for _, want := range []string{"P-core copy-diag (c2):", "copy 11.5", "off128 22.0", "unroll64 19.5", "align128 24.0", "HID5=0x1234"} {
		if !strings.Contains(got, want) {
			t.Errorf("formatCopyDiag missing %q: %s", want, got)
		}
	}
}

func TestMemBWRead(t *testing.T) {
	buf := make([]byte, 1024)
	for i := range buf {
		buf[i] = byte(i*7 + 3)
	}
	got := memBWRead(buf)
	if got == 0 {
		t.Fatal("memBWRead returned 0 on non-zero buffer")
	}
	if got2 := memBWRead(buf); got2 != got {
		t.Fatalf("memBWRead not deterministic: %#x != %#x", got2, got)
	}
}

func TestSummarizeCoreBWClusters(t *testing.T) {
	results := []coreBW{
		{core: 3, read: 18.0, copy: 5.0},
		{core: 0, read: 24.0, copy: 17.0},
		{core: 2, read: 19.0, copy: 5.5},
		{core: 1, read: 25.0, copy: 18.0, moved: true},
	}
	lines := summarizeCoreBW(results, 2)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"E-cluster (2 cores): read 24.0..25.0 (avg 24.5) GB/s, copy 17.0..18.0 (avg 17.5) GB/s",
		"P-cluster (2 cores): read 18.0..19.0 (avg 18.5) GB/s, copy 5.0..5.5 (avg 5.2) GB/s",
		"c0E:24.0/17.0 c1E:25.0/18.0* c2P:19.0/5.5 c3P:18.0/5.0",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("summary missing %q:\n%s", want, joined)
		}
	}
}

func TestSummarizeCoreBWNoClusters(t *testing.T) {
	results := []coreBW{
		{core: -1, read: 30.0, copy: 20.0},
		{core: -1, read: 32.0, copy: 22.0},
	}
	lines := summarizeCoreBW(results, 0)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "single-core (2 cores): read 30.0..32.0 (avg 31.0) GB/s") {
		t.Errorf("unexpected summary:\n%s", joined)
	}
}
