package bootargs

import (
	"strings"
	"testing"
)

// sample is a revision 2 boot_args shaped like what iBoot gives this Mac
// (16 GB at 1 TB). Plain data, built through Encode.
func sample() *Args {
	return &Args{
		Revision:        2,
		Version:         2,
		Layout:          2,
		VirtBase:        0xfffffe0007004000,
		PhysBase:        0x10000000000,
		MemSize:         0x3c0000000,
		TopOfKernelData: 0x10002000000,
		Video:           Video{Base: 0x10380000000, Stride: 3456 * 4, Width: 3456, Height: 2234, Depth: 30 | 1<<16},
		MachineType:     0,
		Devtree:         0xfffffe0007004000 + 0x1000000,
		DevtreeSize:     0x50000,
		Cmdline:         "-v debug=0x14e",
		BootFlags:       1,
		MemSizeActual:   0x400000000,
	}
}

func TestRoundTrip(t *testing.T) {
	for _, rev := range []uint16{1, 2, 3} {
		a := sample()
		a.Revision, a.Layout = rev, int(rev)
		b := a.Encode()
		if len(b) != Size(int(rev)) {
			t.Fatalf("rev %d: %d bytes, want %d", rev, len(b), Size(int(rev)))
		}
		got, err := Parse(b, "")
		if err != nil {
			t.Fatalf("rev %d: %v", rev, err)
		}
		if *got != *a {
			t.Fatalf("rev %d:\n got %+v\nwant %+v", rev, got, a)
		}
	}
}

func TestOffsets(t *testing.T) {
	// m1n1 start.S reads these three from assembly; board/goboot does too.
	if OffPhysBase != 16 || OffMemSize != 24 || OffTopOfKData != 32 {
		t.Fatal("offsets differ from m1n1's BOOTARGS_*")
	}
	if Size(3) != MaxSize || MaxSize != 1152 {
		t.Fatalf("MaxSize %d", MaxSize)
	}
}

func TestOldIBootUsesLayout1(t *testing.T) {
	a := sample()
	a.Revision, a.Layout = 2, 1 // pre-5540 iBoot: says 2, lays out as 1
	b := a.Encode()
	got, err := Parse(b, "iBoot-5000.1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Layout != 1 || got.Cmdline != a.Cmdline || got.MemSizeActual != a.MemSizeActual {
		t.Fatalf("got layout %d cmdline %q", got.Layout, got.Cmdline)
	}
	if got, _ := Parse(b, "iBoot-7429.61.2"); got != nil && got.Layout != 2 {
		t.Fatal("new iBoot must use the revision field")
	}
}

func TestDevtreePhys(t *testing.T) {
	a := sample()
	p, err := a.DevtreePhys()
	if err != nil || p != a.PhysBase+0x1000000 {
		t.Fatalf("%#x %v", p, err)
	}
}

func TestRejects(t *testing.T) {
	cases := map[string]func(*Args){
		"empty RAM":        func(a *Args) { a.MemSize = 0 },
		"kdata below RAM":  func(a *Args) { a.TopOfKernelData = a.PhysBase - 1 },
		"kdata above RAM":  func(a *Args) { a.TopOfKernelData = a.End() + 1 },
		"tree outside RAM": func(a *Args) { a.Devtree = a.VirtBase + a.MemSize },
		"tree below virt":  func(a *Args) { a.Devtree = a.VirtBase - 1 },
	}
	for name, mod := range cases {
		a := sample()
		mod(a)
		if _, err := Parse(a.Encode(), ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse(make([]byte, 10), ""); err == nil {
		t.Error("short buffer accepted")
	}
	b := sample().Encode()
	b[0] = 9
	if _, err := Parse(b, ""); err == nil || !strings.Contains(err.Error(), "revision") {
		t.Errorf("revision 9: %v", err)
	}
}

func TestCmdlineTruncated(t *testing.T) {
	a := sample()
	a.Revision, a.Layout = 1, 1
	a.Cmdline = strings.Repeat("x", 400)
	got, err := Parse(a.Encode(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Cmdline) != 255 {
		t.Fatalf("cmdline %d bytes, want 255 (NUL-terminated in 256)", len(got.Cmdline))
	}
}

func FuzzParse(f *testing.F) {
	f.Add(sample().Encode(), "")
	f.Add(sample().Encode(), "iBoot-5000")
	f.Fuzz(func(t *testing.T, b []byte, fw string) {
		a, err := Parse(b, fw)
		if err == nil {
			_ = a.String()
			if _, err := Parse(a.Encode(), fw); err != nil {
				t.Fatalf("re-encoded args rejected: %v", err)
			}
		}
	})
}
