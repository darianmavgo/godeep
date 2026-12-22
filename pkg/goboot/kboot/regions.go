package kboot

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/pkg/goboot/adtx"
)

const page16K = 0x4000

func alignUp(v, a uint64) uint64 { return (v + a - 1) &^ (a - 1) }

// TopAllocator matches m1n1's top_of_memory_alloc (src/utils.c): it carves
// 16 KB-aligned regions from the top of usable RAM (reducing MemSize, with
// one 16 KB guard page below the first allocation) so /memory excludes them.
type TopAllocator struct {
	PhysBase uint64
	MemSize  *uint64
	guard    bool
	// Write copies initialized bytes into physical memory and cleans caches
	// (nil in host unit tests).
	Write func(phys uint64, data []byte)
}

// Alloc reserves size bytes (rounded up to 16 KB) from the top of RAM.
// If data is non-nil and Write is set, Write is called with a zero-padded
// 16 KB-aligned buffer.
func (a *TopAllocator) Alloc(size uint64, data []byte) uint64 {
	aligned := alignUp(size, page16K)
	*a.MemSize -= aligned
	ret := a.PhysBase + *a.MemSize
	if !a.guard {
		*a.MemSize -= page16K
		a.guard = true
	} else {
		ret += page16K
	}
	if a.Write != nil {
		buf := make([]byte, aligned)
		copy(buf, data)
		a.Write(ret, buf)
	}
	return ret
}

// Segment is one entry from an ADT node's segment-ranges + segment-names.
type Segment struct {
	Phys  uint64
	IOVA  uint64
	Remap uint64
	Size  uint32
	Name  string // cleaned name (leading "__" stripped), or ""
}

// ParseSegments decodes an ADT node's 32-byte segment-ranges entries and
// optional semicolon-separated segment-names (m1n1 dt_reserve_asc_firmware).
func ParseSegments(node, carveout *adt.Node) []Segment {
	if node == nil {
		return nil
	}
	raw, ok := node.Prop("segment-ranges")
	if !ok || len(raw) < 32 {
		return nil
	}
	var names []string
	if sn := adtx.Str(node, "segment-names"); sn != "" {
		names = strings.Split(sn, ";")
	}
	le := binary.LittleEndian
	var out []Segment
	for i := 0; (i+1)*32 <= len(raw); i++ {
		e := raw[i*32:]
		seg := Segment{
			Phys:  le.Uint64(e[0:]),
			IOVA:  le.Uint64(e[8:]),
			Remap: le.Uint64(e[16:]),
			Size:  le.Uint32(e[24:]),
		}
		if i < len(names) {
			nm := names[i]
			if nm == "__OS_LOG" {
				continue
			}
			if nm == "unknown" && carveout != nil {
				if id, ok := findCarveoutRegion(carveout, seg.Phys, uint64(seg.Size)); ok {
					nm = fmt.Sprintf("region%d", id)
				}
			}
			seg.Name = strings.TrimPrefix(nm, "__")
		}
		out = append(out, seg)
	}
	return out
}

func findCarveoutRegion(carveout *adt.Node, paddr, size uint64) (int, bool) {
	if carveout == nil {
		return 0, false
	}
	for _, prop := range carveout.Props {
		if !strings.HasPrefix(prop.Name, "region-id-") || len(prop.Value) < 16 {
			continue
		}
		p := binary.LittleEndian.Uint64(prop.Value[0:])
		s := binary.LittleEndian.Uint64(prop.Value[8:])
		if p == paddr && s == size {
			if id, err := strconv.Atoi(strings.TrimPrefix(prop.Name, "region-id-")); err == nil {
				return id, true
			}
		}
	}
	return 0, false
}

// DARTLookup finds the contiguous IOVA mapped for [paddr, paddr+size) in a
// live DART stream's page tables. dartType is "t6000", "t8020", or "t8110".
type DARTLookup func(dartBase uint64, stream uint32, dartType string, paddr, size uint64) (iova uint64, ok bool)

// SIOMapping is one 16 KB-aligned firmware data buffer allocated for SIO.
type SIOMapping struct {
	Phys, IOVA, Size uint64
}

// SIOParam is one (key, value) pair for apple,sio-firmware-params.
type SIOParam struct {
	Key, Value uint32
}

// SIOFacts holds the SIO firmware segments and fwdata for one SIO instance.
type SIOFacts struct {
	Alias    string // "sio" or "sio1"
	Segments []Segment
	Data     []SIOMapping
	Params   []SIOParam
}

// AVEFacts holds the video encoder's firmware segments and the checksum of
// each, taken before it ever runs: the firmware's data is only good for one
// start, so a driver must know that it is as iBoot left it.
type AVEFacts struct {
	Segments []Segment
	CRC32    []uint32
	DART     []Tunable // for both of its DARTs
}

// parseAVE reads the encoder's nodes; the checksums are the caller's.
func parseAVE(root *adt.Node, carveout *adt.Node) (f AVEFacts) {
	if n := root.Find("/arm-io/ave0"); n != nil {
		f.Segments = ParseSegments(n, carveout)
	}
	if n := root.Find("/arm-io/dart-ave0"); n != nil {
		a, aerr := ParseACIOTunables(n, tunableSpec{adtName: "dart-tunables-instance-0", regSize: 0x4000, required: true})
		b, berr := ParseACIOTunables(n, tunableSpec{adtName: "dart-tunables-instance-1", regSize: 0x4000, required: true})
		if aerr == nil && berr == nil && slices.Equal(a, b) { // else which DART is which isn't known
			f.DART = a
		}
	}
	return f
}

// ISPFacts holds the ISP firmware segments and heap allocation.
// RVBAR and ASCStatus are the coprocessor's reset vector and status,
// read while its internal power domain is on and before that domain is
// power-gated. The gate clears the vector; the kernel writes RVBAR back.
type ISPFacts struct {
	Segments   []Segment
	HeapPhys   uint64
	HeapIOVA   uint64
	HeapSize   uint64
	RVBAR      uint64
	HaveRVBAR  bool // RVBAR was read; publish it even when the value is 0
	ASCStatus  uint32
	HaveStatus bool
}

// CarveoutRegion is one named entry from /chosen/carveout-memory-map or /vram.
type CarveoutRegion struct {
	Base, Size uint64
}

type sioCopyRule struct {
	prop     string
	fwParam  uint32
	keyed    bool
	blobSize int
	keys     []string
}

const sioSpacer = "\xff\xff\xff\xff"

var sioCopyRules = []sioCopyRule{
	{prop: "asio-ascwrap-tunables", fwParam: 0x001e},
	{blobSize: 0x1b80, fwParam: 0x000b},
	{blobSize: 0x1e000, fwParam: 0x000f},
	{blobSize: 0x4000, fwParam: 0x030d},
	{prop: "map-range", fwParam: 0x001a, blobSize: 16, keyed: true,
		keys: []string{sioSpacer, sioSpacer, sioSpacer, "MISC"}},
	{prop: "dmashim", fwParam: 0x0022, blobSize: 32, keyed: true,
		keys: []string{"SSPI", "SUAR", "SAUD", "ADMA", "AAUD"}},
	{prop: "device-type", fwParam: 0x001c, blobSize: 8, keyed: true,
		keys: []string{"dSPI", "dUAR", "dMCA", "dDPA", "dPDM", "dALE", "dAMC", "dAPD"}},
}

func sioFourCC(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// BuildSIOFWData prepares SIO's firmware data buffers and parameter list from
// /arm-io/sio (m1n1 src/sio.c sio_setup_fwdata with MERGE_SIO_FWDATA).
func BuildSIOFWData(node *adt.Node, top *TopAllocator) ([]SIOMapping, []SIOParam, error) {
	if node == nil {
		return nil, nil, fmt.Errorf("sio: missing ADT node")
	}
	type staged struct {
		iova uint64
		size uint64 // 4K-aligned logical size during merging, 16K-aligned at end
		buf  []byte
	}
	const iovaBase = 0x30000
	var chunks []staged
	var params []SIOParam

	addFWData := func(size uint64, paramID uint32) []byte {
		var iova uint64
		var off uint64
		if len(chunks) > 0 {
			last := &chunks[len(chunks)-1]
			if alignUp(last.size, page16K) >= last.size+size {
				iova = last.iova + last.size
				off = last.size
				last.size = alignUp(last.size+size, 0x1000)
				if uint64(len(last.buf)) < alignUp(last.size, page16K) {
					nb := make([]byte, alignUp(last.size, page16K))
					copy(nb, last.buf)
					last.buf = nb
				}
				params = append(params,
					SIOParam{Key: paramID, Value: uint32(iova >> 12)},
					SIOParam{Key: paramID + 1, Value: uint32(size)},
				)
				return last.buf[off : off+size]
			}
		}
		if len(chunks) == 0 {
			iova = iovaBase
		} else {
			prev := chunks[len(chunks)-1]
			iova = alignUp(prev.iova+prev.size, page16K)
		}
		sz4k := alignUp(size, 0x1000)
		chunks = append(chunks, staged{
			iova: iova,
			size: sz4k,
			buf:  make([]byte, alignUp(sz4k, page16K)),
		})
		params = append(params,
			SIOParam{Key: paramID, Value: uint32(iova >> 12)},
			SIOParam{Key: paramID + 1, Value: uint32(size)},
		)
		return chunks[len(chunks)-1].buf[:size]
	}

	for _, rule := range sioCopyRules {
		if rule.prop == "" {
			addFWData(uint64(rule.blobSize), rule.fwParam)
			continue
		}
		blob, ok := node.Prop(rule.prop)
		if !ok {
			return nil, nil, fmt.Errorf("sio: missing ADT property %q", rule.prop)
		}
		if !rule.keyed {
			dst := addFWData(uint64(len(blob)), rule.fwParam)
			copy(dst, blob)
			continue
		}
		nkeys := len(rule.keys)
		dst := addFWData(uint64(nkeys*rule.blobSize), rule.fwParam)
		stride := rule.blobSize + 4
		if len(blob)%stride != 0 {
			return nil, nil, fmt.Errorf("sio: property %q length %d not multiple of %d", rule.prop, len(blob), stride)
		}
		for off := 0; off+stride <= len(blob); off += stride {
			key := binary.LittleEndian.Uint32(blob[off:])
			idx := -1
			for ki, ks := range rule.keys {
				if sioFourCC(ks) == key {
					idx = ki
					break
				}
			}
			if idx < 0 {
				return nil, nil, fmt.Errorf("sio: unknown key %#x in %q", key, rule.prop)
			}
			copy(dst[idx*rule.blobSize:(idx+1)*rule.blobSize], blob[off+4:off+stride])
		}
	}

	mappings := make([]SIOMapping, len(chunks))
	for i, c := range chunks {
		sz := alignUp(c.size, page16K)
		phys := top.Alloc(sz, c.buf[:sz])
		mappings[i] = SIOMapping{Phys: phys, IOVA: c.iova, Size: sz}
	}
	return mappings, params, nil
}

// --- FDT manipulation helpers ---

func maxPhandle(root *fdt.Node) uint32 {
	var mx uint32
	root.Walk(func(n *fdt.Node) {
		if ph := n.Phandle(); ph > mx {
			mx = ph
		}
	})
	return mx
}

func ensurePhandle(root, n *fdt.Node) uint32 {
	if ph := n.Phandle(); ph != 0 {
		return ph
	}
	ph := maxPhandle(root) + 1
	n.Props["phandle"] = u32be(ph)
	return ph
}

// findReservedMem finds a child of /reserved-memory matching name exactly or
// with a unit-address suffix (matching libfdt's fdt_subnode_offset).
func findReservedMem(rm *fdt.Node, name string) *fdt.Node {
	if rm == nil {
		return nil
	}
	for _, c := range rm.Children {
		if c.Name == name || strings.HasPrefix(c.Name, name+"@") {
			return c
		}
	}
	return nil
}

func getOrAddReservedMem(root *fdt.Node, name, compat string, nomap bool, paddr, size uint64) (*fdt.Node, error) {
	rm := root.Find("/reserved-memory")
	if rm == nil {
		return nil, fmt.Errorf("kboot: /reserved-memory not found")
	}
	n := findReservedMem(rm, name)
	if n == nil {
		n = &fdt.Node{
			Name:   name,
			Path:   "/reserved-memory/" + name,
			Parent: rm,
			Props:  map[string][]byte{},
		}
		rm.Children = append(rm.Children, n)
		ensurePhandle(root, n)
	}
	n.Props["reg"] = u64be(paddr, size)
	if compat != "" {
		n.Props["compatible"] = str(compat)
	}
	if nomap {
		n.Props["no-map"] = []byte{}
	}
	return n, nil
}

func appendIOMMUAddr(memNode *fdt.Node, devPhandle uint32, iova, size uint64) {
	b := memNode.Props["iommu-addresses"]
	b = binary.BigEndian.AppendUint32(b, devPhandle)
	b = binary.BigEndian.AppendUint64(b, iova)
	b = binary.BigEndian.AppendUint64(b, size)
	memNode.Props["iommu-addresses"] = b
}

func appendMemRegion(devNode *fdt.Node, memPhandle uint32, name string) {
	devNode.Props["memory-region"] = binary.BigEndian.AppendUint32(devNode.Props["memory-region"], memPhandle)
	if name != "" {
		devNode.Props["memory-region-names"] = append(devNode.Props["memory-region-names"], str(name)...)
	}
}

func appendU32s(n *fdt.Node, prop string, vals ...uint32) {
	b := n.Props[prop]
	for _, v := range vals {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	n.Props[prop] = b
}

func reserveASCSegments(root, devNode *fdt.Node, segs []Segment, remap bool, base, skip uint64) error {
	return reserveSegments(root, devNode, "asc-firmware", segs, remap, base, skip)
}

func reserveSegments(root, devNode *fdt.Node, label string, segs []Segment, remap bool, base, skip uint64) error {
	devPH := ensurePhandle(root, devNode)
	for _, s := range segs {
		if s.Phys == skip {
			continue
		}
		iova := s.IOVA
		if remap {
			iova = s.Remap
		}
		iova |= base
		sz := alignUp(uint64(s.Size), page16K)
		name := fmt.Sprintf("%s@%x", label, s.Phys)
		mn, err := getOrAddReservedMem(root, name, "apple,asc-mem", true, s.Phys, sz)
		if err != nil {
			return err
		}
		appendIOMMUAddr(mn, devPH, iova, sz)
		appendMemRegion(devNode, mn.Phandle(), s.Name)
	}
	return nil
}

func setSIO(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	for _, sio := range f.SIO {
		if len(sio.Segments) == 0 && len(sio.Data) == 0 {
			continue
		}
		n := alias(root, sio.Alias)
		if n == nil {
			continue
		}
		if err := reserveASCSegments(root, n, sio.Segments, true, 0, 0); err != nil {
			return err
		}
		devPH := ensurePhandle(root, n)
		for _, m := range sio.Data {
			name := fmt.Sprintf("sio-firmware-data@%x", m.Phys)
			mn, err := getOrAddReservedMem(root, name, "apple,asc-mem", true, m.Phys, m.Size)
			if err != nil {
				return err
			}
			appendIOMMUAddr(mn, devPH, m.IOVA, m.Size)
			appendMemRegion(n, mn.Phandle(), "")
		}
		for _, p := range sio.Params {
			appendU32s(n, "apple,sio-firmware-params", p.Key, p.Value)
		}
		n.Props["status"] = str("okay")
		note("%s: %d fw segments, %d fwdata buffers, %d params", sio.Alias, len(sio.Segments), len(sio.Data), len(sio.Params))
	}
	return nil
}

// setAVE hands the video encoder's firmware over: its segments at the bus
// addresses iBoot linked them for, and their checksums, under the names
// Linux's driver reads.
func setAVE(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	n := byCompatible(root, "apple,t6000-ave")
	if n == nil || len(f.AVE.Segments) == 0 {
		return nil
	}
	if len(f.AVE.CRC32) != len(f.AVE.Segments) {
		n.Props["status"] = str("disabled")
		note("ave: %d checksums for %d firmware segments, disabled", len(f.AVE.CRC32), len(f.AVE.Segments))
		return nil
	}
	// godeep maps what has this name write-back (kernel/fdt ScanEarly).
	if err := reserveSegments(root, n, "ave-firmware", f.AVE.Segments, false, 0, 0); err != nil {
		return err
	}
	ch := root.Find("/chosen")
	if ch == nil {
		return fmt.Errorf("kboot: no /chosen")
	}
	for i, s := range f.AVE.Segments {
		ch.Props["aurora,ave-"+strings.ToLower(s.Name)+"-crc32"] = str(fmt.Sprintf("%08x", f.AVE.CRC32[i]))
	}
	if len(f.AVE.DART) > 0 {
		refs, err := n.Refs("iommus", "#iommu-cells")
		if err != nil {
			return err
		}
		for _, r := range refs {
			r.Node.Props["apple,tunable"] = encodeTunables(f.AVE.DART)
		}
	}
	note("ave: %d fw segments, checksums %08x, %d DART tunables", len(f.AVE.Segments), f.AVE.CRC32, len(f.AVE.DART))
	return nil
}

func setISP(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	n := alias(root, "isp")
	if n == nil {
		return nil
	}
	if len(f.ISP.Segments) == 0 && f.ISP.HeapSize == 0 {
		return nil
	}
	if err := reserveASCSegments(root, n, f.ISP.Segments, false, 0, 0); err != nil {
		return err
	}
	fw := LookupFirmware(f.IBoot2)
	if fw.Known() {
		n.Props["apple,firmware-version"] = u32be(fw.Num...)
		n.Props["apple,firmware-compat"] = u32be(fw.ISPCompat().Num...)
	}
	if f.ISP.HeapSize == 0 {
		n.Props["status"] = str("disabled")
		note("isp: no heap allocated, disabled")
		return nil
	}
	devPH := ensurePhandle(root, n)
	mn, err := getOrAddReservedMem(root, "isp-heap", "apple,asc-mem", true, f.ISP.HeapPhys, f.ISP.HeapSize)
	if err != nil {
		return err
	}
	appendIOMMUAddr(mn, devPH, f.ISP.HeapIOVA, f.ISP.HeapSize)
	// apple,isp-rvbar is the vector captured before the power gate, including
	// zero (iBoot's vector was 0). Absent means this GoBoot didn't read it.
	if f.ISP.HaveRVBAR {
		n.Props["apple,isp-rvbar"] = u64be(f.ISP.RVBAR)
	}
	if f.ISP.HaveStatus {
		n.Props["apple,isp-asc-status"] = u32be(f.ISP.ASCStatus)
	}
	note("isp: %d fw segments, heap %#x+%#x (iova %#x), rvbar %#x (have %v) status %#x (have %v)", len(f.ISP.Segments), f.ISP.HeapPhys, f.ISP.HeapSize, f.ISP.HeapIOVA, f.ISP.RVBAR, f.ISP.HaveRVBAR, f.ISP.ASCStatus, f.ISP.HaveStatus)
	return nil
}

type dispMapping struct {
	regionADT string
	memFDT    string
	mapDCP    bool
	mapDisp   bool
	mapPIODMA bool
}

var dispRegionsT600x = []dispMapping{
	{"region-id-50", "dcp_data", true, false, false},
	{"region-id-57", "region57", true, false, false},
	{"region-id-94", "region94", true, true, false},
	{"region-id-95", "region95", true, false, true},
	{"region-id-157", "region157", true, true, false},
}

var dcpextRegionsT600x = [][2]dispMapping{
	{{"region-id-73", "dcpext0_data", true, false, false}, {"region-id-74", "region74", true, false, false}},
	{{"region-id-88", "dcpext1_data", true, false, false}, {"region-id-89", "region89", true, false, false}},
	{{"region-id-111", "dcpext2_data", true, false, false}, {"region-id-112", "region112", true, false, false}},
	{{"region-id-119", "dcpext3_data", true, false, false}, {"region-id-120", "region120", true, false, false}},
	{{"region-id-127", "dcpext4_data", true, false, false}, {"region-id-128", "region128", true, false, false}},
	{{"region-id-135", "dcpext5_data", true, false, false}, {"region-id-136", "region136", true, false, false}},
	{{"region-id-143", "dcpext6_data", true, false, false}, {"region-id-144", "region144", true, false, false}},
	{{"region-id-151", "dcpext7_data", true, false, false}, {"region-id-152", "region152", true, false, false}},
}

type dartTarget struct {
	node     *fdt.Node
	phandle  uint32
	dartNode *fdt.Node
	dartBase uint64
	stream   uint32
	dartType string
}

func resolveDARTTarget(root *fdt.Node, aliasName string) (*dartTarget, error) {
	if aliasName == "" {
		return nil, nil
	}
	n := alias(root, aliasName)
	if n == nil {
		return nil, nil
	}
	iommus := n.U32s("iommus")
	if len(iommus) < 2 {
		return nil, fmt.Errorf("kboot: %s has no iommus", aliasName)
	}
	dn := root.ByPhandle(iommus[0])
	if dn == nil {
		return nil, fmt.Errorf("kboot: %s iommu phandle %#x not found", aliasName, iommus[0])
	}
	reg := dn.Reg()
	if len(reg) == 0 {
		return nil, fmt.Errorf("kboot: %s iommu %s has no reg", aliasName, dn.Path)
	}
	dtype := "t6000"
	switch {
	case dn.Compatible("apple,t8110-dart"):
		dtype = "t8110"
	case dn.Compatible("apple,t8103-dart"):
		dtype = "t8020"
	}
	return &dartTarget{
		node:     n,
		phandle:  ensurePhandle(root, n),
		dartNode: dn,
		dartBase: reg[0].Base,
		stream:   iommus[1],
		dartType: dtype,
	}, nil
}

func setDCPFirmwareProps(root *fdt.Node, aliasName string, fw FirmwareVersion) {
	n := alias(root, aliasName)
	if n == nil || !fw.Known() {
		return
	}
	n.Props["apple,firmware-version"] = u32be(fw.Num...)
	n.Props["apple,firmware-compat"] = u32be(fw.DCPCompat().Num...)
}

func addDisplayRegions(root *fdt.Node, dcpAlias, dispAlias, piodmaAlias, compat string,
	maps []dispMapping, regs []CarveoutRegion, lookup DARTLookup, note func(string, ...any)) error {
	dcpT, err := resolveDARTTarget(root, dcpAlias)
	if err != nil || dcpT == nil {
		return err
	}
	dispT, err := resolveDARTTarget(root, dispAlias)
	if err != nil {
		return err
	}
	pioT, err := resolveDARTTarget(root, piodmaAlias)
	if err != nil {
		return err
	}

	mapped := 0
	for i, m := range maps {
		r := regs[i]
		if r.Base == 0 || r.Size == 0 {
			continue
		}
		nodeName := fmt.Sprintf("%s@%x", m.memFDT, r.Base)
		mn, err := getOrAddReservedMem(root, nodeName, compat, true, r.Base, r.Size)
		if err != nil {
			return err
		}
		memPH := mn.Phandle()
		tryMap := func(t *dartTarget) {
			if t == nil || lookup == nil {
				return
			}
			if iova, ok := lookup(t.dartBase, t.stream, t.dartType, r.Base, r.Size); ok {
				appendIOMMUAddr(mn, t.phandle, iova, r.Size)
				mapped++
			}
		}
		if m.mapDCP {
			tryMap(dcpT)
			appendMemRegion(dcpT.node, memPH, m.memFDT)
		}
		if m.mapDisp && dispT != nil {
			tryMap(dispT)
			appendMemRegion(dispT.node, memPH, m.memFDT)
		}
		if m.mapPIODMA && pioT != nil {
			tryMap(pioT)
			appendMemRegion(pioT.node, memPH, m.memFDT)
		}
	}

	if dispT != nil && dispT.dartNode != nil {
		dispT.dartNode.Props["status"] = str("okay")
	}
	dcpT.node.Props["status"] = str("okay")
	note("display: %s: %d regions (%d DART mappings)", dcpAlias, len(maps), mapped)
	return nil
}

func setDisplay(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	if len(f.Carveouts) == 0 && f.VRAM.Size == 0 {
		return nil
	}
	fw := LookupFirmware(f.IBoot2)
	piodmaAlias := "disp0-piodma"
	if alias(root, "disp0_piodma") != nil {
		piodmaAlias = "disp0_piodma"
	}

	if alias(root, "dcp") != nil {
		setDCPFirmwareProps(root, "dcp", fw)
		regs := make([]CarveoutRegion, len(dispRegionsT600x))
		allFound := true
		for i, m := range dispRegionsT600x {
			r, ok := f.Carveouts[m.regionADT]
			if !ok || r.Base == 0 || r.Size == 0 {
				allFound = false
				break
			}
			regs[i] = r
		}
		if allFound {
			if err := addDisplayRegions(root, "dcp", "disp0", piodmaAlias, "apple,asc-mem",
				dispRegionsT600x, regs, f.DARTLookup, note); err != nil {
				return err
			}
		}
	}

	if fw.AtLeast(13, 5) {
		for n, pair := range dcpextRegionsT600x {
			dcpextAlias := fmt.Sprintf("dcpext%d", n)
			if alias(root, dcpextAlias) == nil {
				continue
			}
			setDCPFirmwareProps(root, dcpextAlias, fw)
			r0, ok0 := f.Carveouts[pair[0].regionADT]
			r1, ok1 := f.Carveouts[pair[1].regionADT]
			if ok0 && ok1 && r0.Base != 0 && r1.Base != 0 {
				if err := addDisplayRegions(root, dcpextAlias, "", "", "apple,asc-mem",
					pair[:], []CarveoutRegion{r0, r1}, f.DARTLookup, note); err != nil {
					return err
				}
			}
		}
	}

	if f.VRAM.Base != 0 && f.VRAM.Size != 0 && alias(root, "dcp") != nil {
		vramMap := []dispMapping{{regionADT: "vram", memFDT: "framebuffer", mapDCP: true, mapDisp: true}}
		if err := addDisplayRegions(root, "dcp", "disp0", "", "framebuffer",
			vramMap, []CarveoutRegion{f.VRAM}, f.DARTLookup, note); err != nil {
			return err
		}
	}
	return nil
}
