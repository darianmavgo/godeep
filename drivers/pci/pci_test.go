package pci

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

// fn models one function's config space with sizable BARs.
type fn struct {
	id, class, header uint32
	mask, ro          [6]uint32 // per BAR register: writable bits, read-only bits (0, 0: unimplemented)
	val               [6]uint32
	cmd               uint32
	regs              map[uint64]uint32 // other registers (bridge windows, bus numbers)
}

// ecam models config space: functions by (dev, fn), reads of absent ones
// return all ones.
type ecam struct {
	mu  sync.Mutex
	fns map[[3]int]*fn // bus, device, function
}

// lookup finds the function at off; a bus other than 0 answers only once
// some bridge forwards to it (its secondary..subordinate range covers it).
func (e *ecam) lookup(off uint64) *fn {
	bus := int(off >> 20 & 0xff)
	f := e.fns[[3]int{bus, int(off >> 15 & 31), int(off >> 12 & 7)}]
	if f == nil || bus == 0 {
		return f
	}
	for _, b := range e.fns {
		if r := b.regs[BUS_NUMBERS]; b.header&0x7f == 1 && int(r>>8&0xff) <= bus && bus <= int(r>>16&0xff) && r>>8&0xff != 0 {
			return f
		}
	}
	return nil
}

func (e *ecam) Read32(off uint64) uint32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	f := e.lookup(off)
	if f == nil {
		return 0xffffffff
	}
	switch r := off & 0xfff; {
	case r == VENDOR_ID:
		return f.id
	case r == COMMAND:
		return f.cmd | 0x0010<<16 // capabilities list in status
	case r == CLASS:
		return f.class<<8 | 1
	case r == HEADER_TYPE:
		return f.header << 16
	case r >= BAR0 && r < BAR0+24 && (f.header&0x7f == 0 || r < BAR0+8):
		return f.val[(r-BAR0)/4]
	}
	return f.regs[off&0xfff]
}

func (e *ecam) Write32(off uint64, v uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f := e.lookup(off)
	if f == nil {
		return
	}
	switch r := off & 0xfff; {
	case r == COMMAND:
		if v>>16 != 0 {
			panic("wrote 1s to the write-1-to-clear status register")
		}
		f.cmd = v & 0xffff
	case r >= BAR0 && r < BAR0+24 && (f.header&0x7f == 0 || r < BAR0+8):
		i := (r - BAR0) / 4
		f.val[i] = v&f.mask[i] | f.ro[i]
	default:
		if f.regs == nil {
			f.regs = map[uint64]uint32{}
		}
		f.regs[r] = v
	}
}

// bar64 makes BARs i and i+1 one 64-bit memory BAR of size bytes.
func (f *fn) bar64(i int, size uint32) {
	f.mask[i], f.ro[i], f.val[i] = ^(size - 1), BAR_TYPE_64, BAR_TYPE_64
	f.mask[i+1] = 0xffffffff
}

// bar32 makes BAR i a 32-bit memory BAR (flags: e.g. BAR_PREFETCH).
func (f *fn) bar32(i int, size, flags uint32) {
	f.mask[i], f.ro[i], f.val[i] = ^(size - 1), flags, flags
}

func newECAM() *ecam {
	nvme := &fn{id: 0x0010_1b36, class: 0x010802}
	nvme.bar64(0, 0x4000) // 16 KB
	mf0 := &fn{id: 0x1000_1af4, class: 0x020000, header: 0x80}
	mf0.bar32(1, 0x1000, 0) // 4 KB in BAR1
	io := &fn{id: 0x2000_1af4, class: 0x0c0330}
	io.mask[0], io.ro[0], io.val[0] = 0xffffffe0, BAR_IO, BAR_IO // an I/O BAR: skipped
	io.bar32(2, 0x10000, BAR_PREFETCH)
	return &ecam{fns: map[[3]int]*fn{
		{0, 0, 0}: {id: 0x0008_1b36, class: 0x060000},
		{0, 1, 0}: nvme,
		{0, 2, 0}: mf0,
		{0, 2, 3}: io,
		{0, 4, 0}: {id: 0x000c_1b36, class: 0x060400, header: 1},
	}}
}

var windows = []Window{
	{Space: SpaceIO, PCI: 0, CPU: 0x3eff0000, Size: 0x10000},
	{Space: SpaceMem32, PCI: 0x10000000, CPU: 0x10000000, Size: 0x2eff0000},
	{Space: SpaceMem64, PCI: 0x80_0000_0000, CPU: 0x80_0000_0000, Size: 0x80_0000_0000},
}

func TestScanNamesBCM4387WLAN(t *testing.T) {
	wifi := &fn{id: 0x4433_14e4, class: 0x028000}
	e := &ecam{fns: map[[3]int]*fn{{0, 0, 0}: wifi}}
	fns, err := Scan(e, windows)
	if err != nil {
		t.Fatal(err)
	}
	if len(fns) != 1 || fns[0].Name != "wlan0" || fns[0].Vendor != 0x14e4 || fns[0].Device != 0x4433 {
		t.Fatalf("functions = %+v", fns)
	}
}

func TestScan(t *testing.T) {
	e := newECAM()
	fns, err := Scan(e, windows)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range fns {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "host0 nvme0 net0 xhci0 bridge0" {
		t.Fatalf("functions: %s", got)
	}
	nvme := fns[1]
	if b := nvme.BARs[0]; b.Size != 0x4000 || !b.Is64 || b.CPU%0x4000 != 0 || b.CPU < 0x10000000 {
		t.Fatalf("nvme BAR0 %+v", b)
	}
	if e.fns[[3]int{0, 1, 0}].val[0]&^0xf != uint32(nvme.BARs[0].PCI) || e.fns[[3]int{0, 1, 0}].val[1] != 0 {
		t.Fatal("BAR0 not programmed")
	}
	if e.fns[[3]int{0, 1, 0}].cmd != CMD_MEMORY|CMD_BUS_MASTER {
		t.Fatalf("command %#x", e.fns[[3]int{0, 1, 0}].cmd)
	}
	if b := fns[2].BARs[1]; b.Size != 0x1000 || b.Is64 {
		t.Fatalf("net0 BAR1 %+v", b)
	}
	x := fns[3]
	if x.Fn != 3 || x.BARs[0].Size != 0 || x.BARs[2].Size != 0x10000 || !x.BARs[2].Prefetch {
		t.Fatalf("xhci0 %+v", x)
	}
	// no overlaps
	type r struct{ a, b uint64 }
	var rs []r
	for _, f := range fns {
		for _, b := range f.BARs {
			if b.Size == 0 {
				continue
			}
			for _, o := range rs {
				if b.CPU < o.b && o.a < b.CPU+b.Size {
					t.Fatalf("BARs overlap: %s", f)
				}
			}
			rs = append(rs, r{b.CPU, b.CPU + b.Size})
		}
	}
	if !fns[4].Bridge || !strings.Contains(fns[4].String(), "bridge") {
		t.Fatal("bridge not reported")
	}
}

func TestDriverAddsFunctions(t *testing.T) {
	e := newECAM()
	dev.Register(Driver(func(uint64) mmio.Regs { return e }))
	m := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []dev.Node{{Name: "pcie@10000000", Compatible: Compatible,
		Config: HostConfig{ECAM: 0x40_1000_0000, Windows: windows}}})
	svc, err := m.Get(ctx, "pcie@10000000")
	if err != nil {
		t.Fatal(err)
	}
	if l := svc.(dev.Lister).Devices(); len(l) != 5 {
		t.Fatalf("listed %v", l)
	}
	found := map[string]string{}
	for _, s := range m.List() {
		found[s.Name] = s.Compatible
	}
	if found["nvme0"] != "pciclass,010802" || found["xhci0"] != "pciclass,0c0330" {
		t.Fatalf("devices %v", found)
	}
	if _, ok := found["host0"]; ok {
		t.Fatal("host bridge added as a device")
	}
}

func TestConfigFromFDT(t *testing.T) {
	// as virt virt describes its PCIe host (highmem ECAM)
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("pcie@10000000")
	b.PropStrings("compatible", Compatible)
	b.PropU32("#address-cells", 3)
	b.PropU32("#size-cells", 2)
	b.PropU32("bus-range", 0, 0xff)
	b.PropRegs(2, 2, fdt.Range{Base: 0x40_1000_0000, Size: 0x1000_0000})
	b.PropU32("ranges",
		0x01000000, 0, 0, 0, 0x3eff0000, 0, 0x10000,
		0x02000000, 0, 0x10000000, 0, 0x10000000, 0, 0x2eff0000,
		0x43000000, 0x80, 0, 0x80, 0, 0x80, 0)
	b.End()
	b.End()
	dtb, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(dtb)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ConfigFromFDT(root.Find("/pcie@10000000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.ECAM != 0x40_1000_0000 || len(c.Windows) != 3 {
		t.Fatalf("%+v", c)
	}
	if w := c.Windows[1]; w.Space != SpaceMem32 || w.PCI != 0x10000000 || w.CPU != 0x10000000 || w.Size != 0x2eff0000 {
		t.Fatalf("mem32 %+v", w)
	}
	if w := c.Windows[2]; w.Space != SpaceMem64 || !w.Prefetch || w.CPU != 0x80_0000_0000 {
		t.Fatalf("mem64 %+v", w)
	}
}

// Root ports with devices behind them, one nested: bus numbers, windows,
// and the devices' BARs inside their bridges' windows.
func TestBridges(t *testing.T) {
	disk := &fn{id: 0x0010_1b36, class: 0x010802}
	disk.bar64(0, 0x4000)
	sd := &fn{id: 0x0007_1b36, class: 0x080501}
	sd.bar32(0, 0x100, 0)
	rp := func() *fn { return &fn{id: 0x000c_1b36, class: 0x060400, header: 1} }
	e := &ecam{fns: map[[3]int]*fn{
		{0, 0, 0}: {id: 0x0008_1b36, class: 0x060000},
		{0, 1, 0}: rp(), // root port: bus 1 (a switch: bus 2 behind it)
		{1, 0, 0}: rp(), // the switch's port
		{2, 0, 0}: disk, // nvme behind both
		{0, 2, 0}: rp(), // second root port: bus 3
		{3, 0, 0}: sd,   // sdhci
		{0, 3, 0}: rp(), // an empty slot: bus 4, window closed
	}}
	fns, err := Scan(e, windows)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range fns {
		names = append(names, fmt.Sprintf("%s@%d", f.Name, f.Bus))
	}
	if got := strings.Join(names, " "); got != "host0@0 bridge0@0 bridge1@1 nvme0@2 bridge2@0 mmc0@3 bridge3@0" {
		t.Fatalf("functions: %s", got)
	}
	bus := func(k [3]int) (pri, sec, sub uint32) {
		r := e.fns[k].regs[BUS_NUMBERS]
		return r & 0xff, r >> 8 & 0xff, r >> 16 & 0xff
	}
	for _, c := range []struct {
		k             [3]int
		pri, sec, sub uint32
	}{{[3]int{0, 1, 0}, 0, 1, 2}, {[3]int{1, 0, 0}, 1, 2, 2}, {[3]int{0, 2, 0}, 0, 3, 3}, {[3]int{0, 3, 0}, 0, 4, 4}} {
		if p, s2, sb := bus(c.k); p != c.pri || s2 != c.sec || sb != c.sub {
			t.Fatalf("bridge %v: buses %d/%d/%d, want %d/%d/%d", c.k, p, s2, sb, c.pri, c.sec, c.sub)
		}
	}
	window := func(k [3]int) (lo, hi uint64) {
		r := e.fns[k].regs[MEM_BASE]
		return uint64(r&0xfff0) << 16, uint64(r>>16&0xfff0)<<16 | 0xfffff
	}
	inside := func(k [3]int, b BAR) {
		lo, hi := window(k)
		if b.PCI < lo || b.PCI+b.Size-1 > hi {
			t.Fatalf("BAR %#x+%#x outside bridge %v's window %#x-%#x", b.PCI, b.Size, k, lo, hi)
		}
	}
	inside([3]int{0, 1, 0}, fns[3].BARs[0])
	inside([3]int{1, 0, 0}, fns[3].BARs[0])
	inside([3]int{0, 2, 0}, fns[5].BARs[0])
	if lo, hi := window([3]int{0, 3, 0}); lo <= hi {
		t.Fatalf("empty slot's window open: %#x-%#x", lo, hi)
	}
	if e.fns[[3]int{0, 1, 0}].cmd&CMD_MEMORY == 0 || e.fns[[3]int{2, 0, 0}].cmd&CMD_MEMORY == 0 {
		t.Fatal("decoding not enabled")
	}
}

// Parallels' bus as UEFI leaves it: every BAR assigned, the virtio-gpu
// decoding with GOP's framebuffer in its prefetchable BAR0.
func TestFirmwareBARs(t *testing.T) {
	hda := &fn{id: 0x293e_8086, class: 0x040300}
	hda.bar32(0, 0x4000, 0)
	hda.val[0] = 0x1400_4000
	gpu := &fn{id: 0x1050_1af4, class: 0x030000, cmd: CMD_MEMORY}
	gpu.bar32(0, 0x0400_0000, BAR_PREFETCH) // 64 MB of video memory
	gpu.val[0] = 0x1000_0000 | BAR_PREFETCH
	gpu.bar32(1, 0x1000, 0)
	gpu.val[1] = 0x1400_8000
	fresh := &fn{id: 0x0010_1b36, class: 0x010802} // nothing assigned: placed around the others
	fresh.bar32(0, 0x4000, 0)
	e := &ecam{fns: map[[3]int]*fn{{0, 1, 0}: hda, {0, 10, 0}: gpu, {0, 12, 0}: fresh}}
	w := []Window{{Space: SpaceMem32, PCI: 0x1000_0000, CPU: 0x1000_0000, Size: 0x1000_0000}}
	fns, err := Scan(e, w)
	if err != nil {
		t.Fatal(err)
	}
	if b := fns[0].BARs[0]; b.PCI != 0x1400_4000 || b.Size != 0x4000 || hda.val[0] != 0x1400_4000 {
		t.Errorf("hda BAR0 moved: %+v (reg %#x)", b, hda.val[0])
	}
	g := fns[1]
	if b := g.BARs[0]; b.PCI != 0x1000_0000 || !b.Unsized || !b.Prefetch || gpu.val[0] != 0x1000_0008 {
		t.Errorf("gpu BAR0: %+v (reg %#x)", b, gpu.val[0])
	}
	if b := g.BARs[1]; b.PCI != 0x1400_8000 || b.Size != 0x1000 || gpu.val[1] != 0x1400_8000 {
		t.Errorf("gpu BAR1: %+v (reg %#x)", b, gpu.val[1])
	}
	if gpu.cmd&CMD_MEMORY == 0 {
		t.Error("the live display stopped decoding")
	}
	b := fns[2].BARs[0]
	if b.Size != 0x4000 || b.PCI < 0x1400_0000 || (b.PCI < 0x1400_8000+0x1000 && b.PCI+b.Size > 0x1400_4000) {
		t.Errorf("fresh BAR0 at %#x overlaps firmware BARs or video memory", b.PCI)
	}
}
