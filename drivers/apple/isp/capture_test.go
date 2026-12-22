package isp

import (
	"testing"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
)

func TestCommandLayouts(t *testing.T) {
	pmp := cmdPMP(chipT6000)
	// Packed cmd_pmp_ctrl_set: clock_scratch at 8, bandwidth_scratch at 28
	// (no padding between the clock bit fields and the next u64).
	wantPMP := []byte{
		0x00, 0x00, 0x00, 0x00, 0x1c, 0x00, 0x00, 0x00,
		0x68, 0x08, 0x3d, 0x8e, 0x02, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x08, 0x00, 0x00,
		0x80, 0x09, 0x3d, 0x8e, 0x02, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x08, 0x00, 0x00,
	}
	if len(pmp) != len(wantPMP) || string(pmp) != string(wantPMP) {
		t.Fatalf("PMP\n got %x\nwant %x", pmp, wantPMP)
	}

	dsid := cmdDSID(0x200014000, 0x1000)
	if len(dsid) != 0x14 || dsid[4] != 0x05 || dsid[5] != 0x32 || dsid[16] != 0x00 || dsid[17] != 0x10 {
		t.Fatalf("DSID len %d %x", len(dsid), dsid)
	}
	if dsid[8] != 0x00 || dsid[9] != 0x40 || dsid[10] != 0x01 || dsid[12] != 0x02 {
		t.Fatalf("DSID base %x", dsid[8:16])
	}

	out := cmdOutput(0, 1920, 1080, 1920, 1920)
	if len(out) != 0x38 || out[12] != 0x80 || out[13] != 0x07 || out[16] != 0x38 || out[17] != 0x04 {
		t.Fatalf("output len %d %x", len(out), out)
	}
	if out[20] != colorRec709 || out[24] != fmtYUV2 || out[44] != 0x38 || out[52] != 0x80 {
		t.Fatalf("output fields %x", out)
	}

	pool := cmdPool(0, poolMeta, maxPoolBuffers, 0x4640)
	if len(pool) != 0x9c || pool[12] != poolMeta || pool[14] != maxPoolBuffers {
		t.Fatalf("pool len %d head %x", len(pool), pool[:16])
	}
	if pool[0x94] != 1 || pool[0x98] != 0 {
		t.Fatalf("pool tail %x", pool[0x90:])
	}

	temporal := cmdTemporal(0, 0)
	if len(temporal) != 0x14 || temporal[4] != 0x00 || temporal[5] != 0xc1 {
		t.Fatalf("temporal %x", temporal[:8])
	}
}

func TestIPCAckAndBufList(t *testing.T) {
	// Page-heap objects are aligned, which atomic 64-bit accesses require.
	mem := make([]byte, 64*1024)
	sent := Msg{Arg: [8]uint64{0x1000, 0x20, 0x40, 0, 0, 0, 0, 1}}
	if err := writeMsg(mem, 1, sent); err != nil {
		t.Fatal(err)
	}
	if txDone(mem, 1, sent) {
		t.Fatal("unacked slot looked done")
	}
	got, err := readMsg(mem, 1)
	if err != nil || got != sent {
		t.Fatalf("read %v %v", got, err)
	}
	acked := sent
	acked.Arg[0] |= flagAck
	if err := writeMsg(mem, 1, acked); err != nil {
		t.Fatal(err)
	}
	if !txDone(mem, 1, sent) {
		t.Fatal("acked slot not done")
	}
	idle := Msg{}
	busy := Msg{Arg: [8]uint64{1}}
	if !idle.idle() || busy.idle() || !acked.acked() {
		t.Fatal("idle/ack classification")
	}
	term := Msg{Arg: [8]uint64{flagTerminalAck}}
	if !term.acked() {
		t.Fatal("terminal ack")
	}

	dst := make([]byte, 64*1024)
	n, err := encodeSubmit(dst, []uint64{0x1111}, []submitFrame{{IOVA: 0x20000, YSize: 0x1000}})
	if err != nil {
		t.Fatal(err)
	}
	if dma.Load64(dst, 0) != 1 || dma.Load64(dst, 8) != 2 || n != 16+2*0x40 {
		t.Fatalf("submit header type %d n %d len %d", dma.Load64(dst, 0), dma.Load64(dst, 8), n)
	}
	items, err := parseBufList(dst[:n])
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].IOVAs[0] != 0x1111 || items[0].NumPlanes != 1 || items[0].Pool != poolMeta || items[0].Flags[0] != planeFlag {
		t.Fatalf("meta item %+v", items[0])
	}
	if items[1].IOVAs[0] != 0x20000 || items[1].IOVAs[1] != 0x21000 || items[1].NumPlanes != 2 || items[1].Pool != poolRendered || items[1].Flags[1] != planeFlag {
		t.Fatalf("frame item %+v", items[1])
	}
}

func TestSharedMallocClass(t *testing.T) {
	a := dma.New(dma.Region{Base: 0x80000000, Mem: make([]byte, 1<<20)})
	b := &booter{alloc: a}
	rsp, ok := b.onSM(Msg{Arg: [8]uint64{0, btSurfSize, surfMisc}})
	if !ok || rsp.Arg[0]&uint64(flagAck) == 0 || b.bt == nil || len(b.surfs) != 1 {
		t.Fatalf("MISC bt: ok %v rsp %#x bt %v surfs %d", ok, rsp.Arg[0], b.bt != nil, len(b.surfs))
	}
	rsp, ok = b.onSM(Msg{Arg: [8]uint64{0, 0x1000, surfLog}})
	if !ok || b.bt == nil || len(b.surfs) != 2 || b.surfs[1].typ != surfLog {
		t.Fatalf("LOG: ok %v surfs %d", ok, len(b.surfs))
	}
	freeIOVA := b.surfs[0].buf.Bus
	rsp, ok = b.onSM(Msg{Arg: [8]uint64{freeIOVA, 0, 0}})
	if !ok || rsp.Arg[0] != freeIOVA|flagAck || len(b.surfs) != 2 {
		t.Fatalf("free: ok %v rsp %#x surfs %d", ok, rsp.Arg[0], len(b.surfs))
	}
	if _, ok = b.onSM(Msg{Arg: [8]uint64{0, 0, 0}}); ok {
		t.Fatal("zero size accepted")
	}
	if _, ok = b.onSM(Msg{Arg: [8]uint64{0, 32 << 20, 0}}); ok {
		t.Fatal("huge size accepted")
	}
}

func TestNoteReturnCopiesFrame(t *testing.T) {
	a := dma.New(dma.Region{Base: 0x1_0000_4000, Mem: make([]byte, 1<<20)})
	buf, err := a.Alloc(64, dart.PageSize)
	if err != nil {
		t.Fatal(err)
	}
	copy(buf.Bytes[:6], []byte{235, 235, 235, 235, 128, 128})
	b := &booter{want: true, frames: []frameSlot{{buf: buf, w: 2, h: 2, stride: 2, ySize: 4, submitted: true}}}
	b.noteReturn(uint64(uint32(buf.Bus)), true)
	if len(b.ready) != 1 || b.frames[0].submitted {
		t.Fatalf("have %d submitted %v", len(b.ready), b.frames[0].submitted)
	}
	buf.Bytes[0] = 0
	pix, err := NV12ToXRGB(b.ready[0])
	if err != nil {
		t.Fatal(err)
	}
	if pix[0] != 255 || pix[1] != 255 || pix[2] != 255 || pix[3] != 0xff {
		t.Fatalf("copied frame became %v", pix[:4])
	}
	b.ready = nil
	b.noteReturn(buf.Bus+8, true)
	if len(b.ready) != 0 {
		t.Fatal("unrelated IOVA copied a frame")
	}
}

func TestPickPreviewAndPresets(t *testing.T) {
	ps := []Preset{
		{OutW: 640, OutH: 480},
		{OutW: 1760, OutH: 1328, Index: 3},
		{OutW: 1920, OutH: 1080, Index: 1},
	}
	got, ok := pickPreview(ps)
	if !ok || got.OutW != 1920 || got.OutH != 1080 || got.Index != 1 {
		t.Fatalf("preview %+v ok %v", got, ok)
	}
	got, ok = pickPreview(ps[:2])
	if !ok || got.OutW != 1760 || got.OutH != 1328 {
		t.Fatalf("largest %+v", got)
	}
	if _, ok = pickPreview(nil); ok {
		t.Fatal("empty preview")
	}

	n := ispNode(t, Compatible, true)
	gotps := parsePresets(n)
	if len(gotps) != 2 || gotps[0].OutW != 1920 || gotps[1].CropW != 1760 {
		t.Fatalf("presets %+v", gotps)
	}
	if parsePresets(&fdt.Node{}) != nil {
		t.Fatal("missing sensor-presets")
	}
}

func TestConfigFromFDTPresetsOptional(t *testing.T) {
	with, err := ConfigFromFDT(ispNode(t, Compatible, true))
	if err != nil {
		t.Fatal(err)
	}
	if !with.HasHW || with.HW.PMU != 0x28e584000 || with.HW.DSIDCount != 1 || with.HeapTop != 0xf00000 || len(with.Presets) != 2 || with.Temporal != 0 {
		t.Fatalf("with presets: hw %v pmu %#x dsid %d heap %#x presets %d temporal %d", with.HasHW, with.HW.PMU, with.HW.DSIDCount, with.HeapTop, len(with.Presets), with.Temporal)
	}
	without, err := ConfigFromFDT(ispNode(t, CompatibleBase, false))
	if err != nil {
		t.Fatal(err)
	}
	if without.HasHW || without.Presets != nil || without.HeapTop != 0xf00000 {
		t.Fatalf("without: hw %v presets %v heap %#x", without.HasHW, without.Presets, without.HeapTop)
	}
}

func ispNode(t *testing.T, compat string, presets bool) *fdt.Node {
	t.Helper()
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("soc")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)
	b.Begin("heap@103c0000000")
	b.PropU32("phandle", 1)
	b.PropRegs(2, 2, fdt.Range{Base: 0x103_c000_0000, Size: 0xb0_0000})
	b.PropU32("iommu-addresses", 2, 0, 0x40_0000, 0, 0xb0_0000)
	b.End()
	b.Begin("isp@384000000")
	b.PropStrings("compatible", compat)
	b.PropU32("phandle", 2)
	b.PropStrings("reg-names", "coproc", "mbox", "gpio", "mbox2")
	b.PropRegs(2, 2,
		fdt.Range{Base: 0x3_8400_0000, Size: 0x200_0000},
		fdt.Range{Base: 0x3_8600_0000, Size: 0x1000},
		fdt.Range{Base: 0x3_8600_1000, Size: 0x1000},
		fdt.Range{Base: 0x3_8600_2000, Size: 0x1000},
	)
	b.PropU32("apple,platform-id", 3)
	b.PropU32("apple,dart-vm-size", 0, 0xa000_0000)
	b.PropU32("memory-region", 1)
	b.PropStrings("memory-region-names", "heap")
	b.PropU32("apple,temporal-filter", 0)
	if presets {
		b.Begin("sensor-presets")
		b.Begin("preset@0")
		b.PropU32("apple,config-index", 1)
		b.PropU32("apple,input-size", 1920, 1080)
		b.PropU32("apple,output-size", 1920, 1080)
		b.PropU32("apple,crop", 0, 0, 1920, 1080)
		b.End()
		b.Begin("preset@1")
		b.PropU32("apple,config-index", 3)
		b.PropU32("apple,input-size", 1760, 1328)
		b.PropU32("apple,output-size", 1760, 1328)
		b.PropU32("apple,crop", 0, 0, 1760, 1328)
		b.End()
		b.Begin("preset@bad")
		b.PropU32("apple,config-index", 9)
		b.End()
		b.Begin("preset@zero")
		b.PropU32("apple,config-index", 8)
		b.PropU32("apple,input-size", 640, 480)
		b.PropU32("apple,output-size", 0, 0)
		b.PropU32("apple,crop", 0, 0, 0, 0)
		b.End()
		b.End()
	}
	b.End()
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
	n := root.Find("/soc/isp@384000000")
	if n == nil {
		t.Fatal("isp node missing")
	}
	return n
}

func TestNV12AndLetterbox(t *testing.T) {
	white := Frame{Width: 2, Height: 2, StrideY: 2, StrideUV: 2, NV12: []byte{235, 235, 235, 235, 128, 128}}
	pix, err := NV12ToXRGB(white)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 255 || pix[i+1] != 255 || pix[i+2] != 255 || pix[i+3] != 0xff {
			t.Fatalf("white pixel %v", pix[i:i+4])
		}
	}
	black := white
	black.NV12 = []byte{16, 16, 16, 16, 128, 128}
	pix, err = NV12ToXRGB(black)
	if err != nil {
		t.Fatal(err)
	}
	if pix[0] != 0 || pix[1] != 0 || pix[2] != 0 || pix[3] != 0xff {
		t.Fatalf("black pixel %v", pix[:4])
	}
	gray := white
	gray.NV12 = []byte{126, 126, 126, 126, 128, 128}
	pix, err = NV12ToXRGB(gray)
	if err != nil {
		t.Fatal(err)
	}
	if pix[0] != 128 || pix[1] != 128 || pix[2] != 128 {
		t.Fatalf("gray pixel %v", pix[:4])
	}
	odd := white
	odd.Width = 3
	if _, err = NV12ToXRGB(odd); err == nil {
		t.Fatal("odd width accepted")
	}

	src := []byte{
		1, 2, 3, 255, 4, 5, 6, 255,
		7, 8, 9, 255, 10, 11, 12, 255,
	}
	dst := make([]byte, 4*6*4)
	if err := Letterbox(dst, 4*6, 6, 4, src, 2, 2); err != nil {
		t.Fatal(err)
	}
	// scale 2, origin (1, 0): the source's first pixel lands at x=1.
	if dst[4] != 1 || dst[5] != 2 || dst[6] != 3 || dst[0] != 0 {
		t.Fatalf("letterbox %v", dst[:8])
	}

	wide := make([]byte, 4*4*2)
	for x := 0; x < 4; x++ {
		wide[4*x] = byte(10 + x)
		wide[4*x+3] = 255
	}
	small := make([]byte, 4*2*2)
	if err := Letterbox(small, 8, 2, 2, wide, 4, 2); err != nil {
		t.Fatal(err)
	}
	if small[0] != 10 || small[4] != 12 {
		t.Fatalf("downscale %v", small[:8])
	}
}
