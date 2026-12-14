package kboot

import (
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"math/bits"
	"strings"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/pkg/goboot/adtx"
)

// Tunable is one (offset, mask, value) masked register write for FDT
// apple,tunable-* properties.
type Tunable struct {
	Off, Mask, Val uint32
}

// ACIOFacts holds the tunables and DROM extracted from one /arm-io/acio<N> node.
type ACIOFacts struct {
	Port        int
	RegBase     uint64 // ADT reg[2], matched against FDT reg[0]
	RCTunables  []Tunable
	NHITunables []Tunable
	DROM        []byte
}

// PCIECFacts holds tunables from /arm-io/apciec<N> for FDT alias usb4_<N>_pcie.
type PCIECFacts struct {
	Alias        string
	PortTunables []Tunable
	Debug        []Tunable
	Fabric       []Tunable
	RC           []Tunable
}

// ATCFacts holds tunables and fuses from one /arm-io/atc-phy<N> node.
type ATCFacts struct {
	Port     int
	RegBase  uint64 // ADT reg[0], matched against FDT reg[3]
	Fuses    []Tunable
	Tunables map[string][]Tunable
}

type tunableSpec struct {
	adtName  string
	fdtName  string
	regOff   uint32
	regSize  uint32
	required bool
}

var usb4RCTunables = []tunableSpec{
	{"top_tunables", "apple,tunable-rc", 0x0, 0x4000, true},
	{"hbw_fabric_tunables", "apple,tunable-rc", 0x4000, 0x4000, true},
	{"lbw_fabric_tunables", "apple,tunable-rc", 0x8000, 0x4000, true},
}

var usb4NHITunables = []tunableSpec{
	{"hi_up_tx_desc_fabric_tunables", "apple,tunable-nhi", 0xf0000, 0x4000, true},
	{"hi_up_tx_data_fabric_tunables", "apple,tunable-nhi", 0xec000, 0x4000, true},
	{"hi_up_rx_desc_fabric_tunables", "apple,tunable-nhi", 0xe8000, 0x4000, true},
	{"hi_up_wr_fabric_tunables", "apple,tunable-nhi", 0xf4000, 0x4000, true},
	{"hi_up_merge_fabric_tunables", "apple,tunable-nhi", 0xf8000, 0x4000, true},
	{"hi_dn_merge_fabric_tunables", "apple,tunable-nhi", 0xfc000, 0x4000, true},
	{"fw_int_ctl_management_tunables", "apple,tunable-nhi", 0x4000, 0x4000, true},
}

var pciecPortSpec = tunableSpec{"apcie-config-tunables", "apple,tunable", 0, 0x4000, true}

var pciecSpecs = []tunableSpec{
	{"atc-apcie-debug-tunables", "apple,tunable-debug", 0, 0x2000, true},
	{"atc-apcie-fabric-tunables", "apple,tunable-fabric", 0, 0x4000, true},
	{"atc-apcie-rc-tunables", "apple,tunable-rc", 0, 0x4000, true},
}

var atcTunableSpecs = []tunableSpec{
	{"tunable_ATC0AXI2AF", "apple,tunable-axi2af", 0x0, 0x4000, true},
	{"tunable_ATC_FABRIC", "apple,tunable-common-b", 0x45000, 0x4000, true},
	{"tunable_USB_ACIOPHY_TOP", "apple,tunable-common-b", 0x0, 0x4000, true},
	{"tunable_AUS_CMN_SHM", "apple,tunable-common-b", 0xa00, 0x4000, true},
	{"tunable_AUS_CMN_TOP", "apple,tunable-common-b", 0x800, 0x4000, true},
	{"tunable_AUSPLL_CORE", "apple,tunable-common-b", 0x2200, 0x4000, true},
	{"tunable_AUSPLL_TOP", "apple,tunable-common-b", 0x2000, 0x4000, true},
	{"tunable_CIO3PLL_CORE", "apple,tunable-common-b", 0x2a00, 0x4000, true},
	{"tunable_CIO3PLL_TOP", "apple,tunable-common-b", 0x2800, 0x4000, true},
	{"tunable_CIO_CIO3PLL_TOP", "apple,tunable-common-b", 0x2800, 0x4000, false},
	{"tunable_DP_LN0_AUSPMA_TX_TOP", "apple,tunable-lane0-dp", 0xc000, 0x1000, true},
	{"tunable_DP_LN1_AUSPMA_TX_TOP", "apple,tunable-lane1-dp", 0x13000, 0x1000, true},
	{"tunable_USB_LN0_AUSPMA_TX_TOP", "apple,tunable-lane0-usb", 0xc000, 0x1000, true},
	{"tunable_USB_LN0_AUSPMA_RX_TOP", "apple,tunable-lane0-usb", 0x9000, 0x1000, true},
	{"tunable_USB_LN0_AUSPMA_RX_SHM", "apple,tunable-lane0-usb", 0xb000, 0x1000, true},
	{"tunable_USB_LN0_AUSPMA_RX_EQ", "apple,tunable-lane0-usb", 0xa000, 0x1000, true},
	{"tunable_USB_LN1_AUSPMA_TX_TOP", "apple,tunable-lane1-usb", 0x13000, 0x1000, true},
	{"tunable_USB_LN1_AUSPMA_RX_TOP", "apple,tunable-lane1-usb", 0x10000, 0x1000, true},
	{"tunable_USB_LN1_AUSPMA_RX_SHM", "apple,tunable-lane1-usb", 0x12000, 0x1000, true},
	{"tunable_USB_LN1_AUSPMA_RX_EQ", "apple,tunable-lane1-usb", 0x11000, 0x1000, true},
	{"tunable_CIO_LN0_AUSPMA_TX_TOP", "apple,tunable-lane0-cio", 0xc000, 0x1000, true},
	{"tunable_CIO_LN0_AUSPMA_RX_TOP", "apple,tunable-lane0-cio", 0x9000, 0x1000, true},
	{"tunable_CIO_LN0_AUSPMA_RX_SHM", "apple,tunable-lane0-cio", 0xb000, 0x1000, true},
	{"tunable_CIO_LN0_AUSPMA_RX_EQ", "apple,tunable-lane0-cio", 0xa000, 0x1000, true},
	{"tunable_CIO_LN1_AUSPMA_TX_TOP", "apple,tunable-lane1-cio", 0x13000, 0x1000, true},
	{"tunable_CIO_LN1_AUSPMA_RX_TOP", "apple,tunable-lane1-cio", 0x10000, 0x1000, true},
	{"tunable_CIO_LN1_AUSPMA_RX_SHM", "apple,tunable-lane1-cio", 0x12000, 0x1000, true},
	{"tunable_CIO_LN1_AUSPMA_RX_EQ", "apple,tunable-lane1-cio", 0x11000, 0x1000, true},
}

// ParseACIOTunables decodes 24-byte struct acio_tunable records from an ADT
// property (offset u32, size u32 in bytes, mask u64, value u64).
func ParseACIOTunables(n *adt.Node, spec tunableSpec) ([]Tunable, error) {
	raw, ok := n.Prop(spec.adtName)
	if !ok {
		if spec.required {
			return nil, fmt.Errorf("adt: tunable %s missing", spec.adtName)
		}
		return nil, nil
	}
	if len(raw)%24 != 0 {
		return nil, fmt.Errorf("adt: tunable %s length %d not multiple of 24", spec.adtName, len(raw))
	}
	le := binary.LittleEndian
	out := make([]Tunable, 0, len(raw)/24)
	for o := 0; o < len(raw); o += 24 {
		off := le.Uint32(raw[o:])
		sz := le.Uint32(raw[o+4:])
		mask := uint32(le.Uint64(raw[o+8:]))
		val := uint32(le.Uint64(raw[o+16:]))
		if sz != 4 || off%4 != 0 || off+4 > spec.regSize {
			return nil, fmt.Errorf("adt: tunable %s bad entry off=%#x size=%d", spec.adtName, off, sz)
		}
		out = append(out, Tunable{Off: off + spec.regOff, Mask: mask, Val: val})
	}
	return out, nil
}

// ParseATCTunables decodes 12-byte struct atc_tunable records from an ADT
// property (offset:24 | size:8 in bits, mask u32, value u32).
func ParseATCTunables(n *adt.Node, spec tunableSpec) ([]Tunable, error) {
	raw, ok := n.Prop(spec.adtName)
	if !ok && spec.adtName == "tunable_ATC0AXI2AF" {
		raw, ok = n.Prop("tunable_ATCAXI2AF")
	}
	if !ok {
		if spec.required {
			return nil, fmt.Errorf("adt: atc tunable %s missing", spec.adtName)
		}
		return nil, nil
	}
	if len(raw)%12 != 0 {
		return nil, fmt.Errorf("adt: atc tunable %s length %d not multiple of 12", spec.adtName, len(raw))
	}
	le := binary.LittleEndian
	out := make([]Tunable, 0, len(raw)/12)
	for o := 0; o < len(raw); o += 12 {
		word := le.Uint32(raw[o:])
		off := word & 0xffffff
		sz := word >> 24
		mask := le.Uint32(raw[o+4:])
		val := le.Uint32(raw[o+8:])
		if sz != 32 || off%4 != 0 || off+4 > spec.regSize {
			return nil, fmt.Errorf("adt: atc tunable %s bad entry off=%#x bits=%d", spec.adtName, off, sz)
		}
		out = append(out, Tunable{Off: off + spec.regOff, Mask: mask, Val: val})
	}
	return out, nil
}

// USB4RouterUUID computes Apple's deterministic USB4 host router base UUID
// from /chosen unique-chip-id and chip-id (m1n1 rust/src/usb4.rs).
func USB4RouterUUID(uniqueChipID uint64, chipID uint32) uint64 {
	platformSalt := [16]byte{
		0xa6, 0xdd, 0x4c, 0xcb, 0xb5, 0xe8, 0x4a, 0xf5,
		0xac, 0xdd, 0xb6, 0xdc, 0x6a, 0x05, 0x42, 0xb8,
	}
	dromSalt := [16]byte{
		0x06, 0xbf, 0x07, 0x64, 0x05, 0x78, 0x4a, 0xaa,
		0x85, 0xb4, 0x79, 0x08, 0x34, 0x8e, 0xe3, 0x43,
	}
	var buf [16 + 8 + 4]byte
	copy(buf[0:16], platformSalt[:])
	binary.LittleEndian.PutUint64(buf[16:24], uniqueChipID)
	binary.LittleEndian.PutUint32(buf[24:28], chipID)
	h1 := sha1.Sum(buf[:])
	var uuid [16]byte
	copy(uuid[:], h1[:16])
	uuid[6] = 0x50 | (uuid[6] & 0x0f)
	uuid[8] = 0x80 | (uuid[8] & 0x3f)

	var buf2 [32]byte
	copy(buf2[0:16], uuid[:])
	copy(buf2[16:32], dromSalt[:])
	h2 := sha1.Sum(buf2[:])
	u := binary.LittleEndian.Uint64(h2[:8])
	return (u & 0xffff_ffff_fff0) | (uint64(0x05ac) << 48)
}

// CRC8 computes the Thunderbolt DROM header CRC-8 (poly 0x07, init 0xff).
func CRC8(b []byte) byte {
	v := byte(0xff)
	for _, x := range b {
		v ^= x
		for range 8 {
			if v&0x80 != 0 {
				v = (v << 1) ^ 0x07
			} else {
				v <<= 1
			}
		}
	}
	return v
}

// PatchUSB4DROM patches the router UUID into a copy of the ADT thunderbolt-drom
// blob and updates its CRC-8 header byte (m1n1 dt_copy_usb4_drom).
func PatchUSB4DROM(raw []byte, routerUUID uint64) []byte {
	if len(raw) < 9 || len(raw) > 256 {
		return nil
	}
	out := append([]byte(nil), raw...)
	binary.LittleEndian.PutUint64(out[1:9], routerUUID)
	out[0] = CRC8(out[1:9])
	return out
}

// ATC PHY fuse descriptors for t6000 (m1n1 src/kboot_atc.c).
type atcFuse struct {
	addr    uint64
	bit     uint8
	length  uint8
	regOff  uint32
	regMask uint32
}

const (
	cio3pllDCONctrl       = 0x2a38
	cio3pllDCOCoarse0     = 0x7f << 0  // GENMASK(6, 0)
	cio3pllDCOCoarse1     = 0x7f << 17 // GENMASK(23, 17)
	cio3pllFracnCan       = 0x2aa4
	cio3pllDLLStartCap    = 0x3 << 17 // GENMASK(18, 17)
	cio3pllDTCVreg        = 0x2a20
	cio3pllDTCVregAdj     = 0x7 << 14 // GENMASK(16, 14)
	ausCommonShimVreg     = 0x0a04
	ausVregTrim           = 0x1f << 2 // GENMASK(6, 2)
	auspllDCOEfuseSpare   = 0x222c
	auspllRodcoEncap      = 0x3 << 9  // GENMASK(10, 9)
	auspllRodcoBiasAdj    = 0x7 << 12 // GENMASK(14, 12)
	auspllFracnCan        = 0x22a4
	auspllDLLStartCap     = 0x3 << 17 // GENMASK(18, 17)
	auspllClkoutDTCVreg   = 0x2220
	auspllDTCVregAdj      = 0x7 << 14 // GENMASK(16, 14)
)

var atcFusesT6000 = map[int][]atcFuse{
	0: {
		{0x2922bca14, 5, 6, cio3pllDCONctrl, cio3pllDCOCoarse0},
		{0x2922bca14, 11, 6, cio3pllDCONctrl, cio3pllDCOCoarse1},
		{0x2922bca14, 17, 2, cio3pllFracnCan, cio3pllDLLStartCap},
		{0x2922bca14, 19, 3, cio3pllDTCVreg, cio3pllDTCVregAdj},
		{0x2922bca14, 0, 5, ausCommonShimVreg, ausVregTrim},
		{0x2922bca10, 25, 2, auspllDCOEfuseSpare, auspllRodcoEncap},
		{0x2922bca10, 22, 3, auspllDCOEfuseSpare, auspllRodcoBiasAdj},
		{0x2922bca10, 30, 2, auspllFracnCan, auspllDLLStartCap},
		{0x2922bca10, 27, 3, auspllClkoutDTCVreg, auspllDTCVregAdj},
		{0x2922bca14, 0, 5, ausCommonShimVreg, ausVregTrim},
	},
	1: {
		{0x2922bca18, 15, 6, cio3pllDCONctrl, cio3pllDCOCoarse0},
		{0x2922bca18, 21, 6, cio3pllDCONctrl, cio3pllDCOCoarse1},
		{0x2922bca18, 27, 2, cio3pllFracnCan, cio3pllDLLStartCap},
		{0x2922bca18, 29, 3, cio3pllDTCVreg, cio3pllDTCVregAdj},
		{0x2922bca18, 10, 5, ausCommonShimVreg, ausVregTrim},
		{0x2922bca18, 3, 2, auspllDCOEfuseSpare, auspllRodcoEncap},
		{0x2922bca18, 0, 3, auspllDCOEfuseSpare, auspllRodcoBiasAdj},
		{0x2922bca18, 8, 2, auspllFracnCan, auspllDLLStartCap},
		{0x2922bca18, 5, 3, auspllClkoutDTCVreg, auspllDTCVregAdj},
		{0x2922bca18, 10, 5, ausCommonShimVreg, ausVregTrim},
	},
	2: {
		{0x2922bca1c, 25, 6, cio3pllDCONctrl, cio3pllDCOCoarse0},
		{0x2922bca1c, 31, 6, cio3pllDCONctrl, cio3pllDCOCoarse1},
		{0x2922bca20, 5, 2, cio3pllFracnCan, cio3pllDLLStartCap},
		{0x2922bca20, 7, 3, cio3pllDTCVreg, cio3pllDTCVregAdj},
		{0x2922bca1c, 20, 5, ausCommonShimVreg, ausVregTrim},
		{0x2922bca1c, 13, 2, auspllDCOEfuseSpare, auspllRodcoEncap},
		{0x2922bca1c, 10, 3, auspllDCOEfuseSpare, auspllRodcoBiasAdj},
		{0x2922bca1c, 18, 2, auspllFracnCan, auspllDLLStartCap},
		{0x2922bca1c, 15, 3, auspllClkoutDTCVreg, auspllDTCVregAdj},
		{0x2922bca1c, 20, 5, ausCommonShimVreg, ausVregTrim},
	},
	3: {
		{0x2922bca24, 3, 6, cio3pllDCONctrl, cio3pllDCOCoarse0},
		{0x2922bca24, 9, 6, cio3pllDCONctrl, cio3pllDCOCoarse1},
		{0x2922bca24, 15, 2, cio3pllFracnCan, cio3pllDLLStartCap},
		{0x2922bca24, 17, 3, cio3pllDTCVreg, cio3pllDTCVregAdj},
		{0x2922bca20, 30, 5, ausCommonShimVreg, ausVregTrim},
		{0x2922bca20, 23, 2, auspllDCOEfuseSpare, auspllRodcoEncap},
		{0x2922bca20, 20, 3, auspllDCOEfuseSpare, auspllRodcoBiasAdj},
		{0x2922bca20, 28, 2, auspllFracnCan, auspllDLLStartCap},
		{0x2922bca20, 25, 3, auspllClkoutDTCVreg, auspllDTCVregAdj},
		{0x2922bca20, 30, 5, ausCommonShimVreg, ausVregTrim},
	},
	4: {
		{0x22922bca14, 5, 6, cio3pllDCONctrl, cio3pllDCOCoarse0},
		{0x22922bca14, 11, 6, cio3pllDCONctrl, cio3pllDCOCoarse1},
		{0x22922bca14, 17, 2, cio3pllFracnCan, cio3pllDLLStartCap},
		{0x22922bca14, 19, 3, cio3pllDTCVreg, cio3pllDTCVregAdj},
		{0x22922bca14, 0, 5, ausCommonShimVreg, ausVregTrim},
		{0x22922bca10, 25, 2, auspllDCOEfuseSpare, auspllRodcoEncap},
		{0x22922bca10, 22, 3, auspllDCOEfuseSpare, auspllRodcoBiasAdj},
		{0x22922bca10, 30, 2, auspllFracnCan, auspllDLLStartCap},
		{0x22922bca10, 27, 3, auspllClkoutDTCVreg, auspllDTCVregAdj},
		{0x22922bca14, 0, 5, ausCommonShimVreg, ausVregTrim},
	},
	5: {
		{0x22922bca18, 15, 6, cio3pllDCONctrl, cio3pllDCOCoarse0},
		{0x22922bca18, 21, 6, cio3pllDCONctrl, cio3pllDCOCoarse1},
		{0x22922bca18, 27, 2, cio3pllFracnCan, cio3pllDLLStartCap},
		{0x22922bca18, 29, 3, cio3pllDTCVreg, cio3pllDTCVregAdj},
		{0x22922bca18, 10, 5, ausCommonShimVreg, ausVregTrim},
		{0x22922bca18, 3, 2, auspllDCOEfuseSpare, auspllRodcoEncap},
		{0x22922bca18, 0, 3, auspllDCOEfuseSpare, auspllRodcoBiasAdj},
		{0x22922bca18, 8, 2, auspllFracnCan, auspllDLLStartCap},
		{0x22922bca18, 5, 3, auspllClkoutDTCVreg, auspllDTCVregAdj},
		{0x22922bca18, 10, 5, ausCommonShimVreg, ausVregTrim},
	},
}

// ReadATCFusesT6000 reads the t6000 ATC PHY efuses for port using read32
// (two 32-bit reads per fuse, matching m1n1 read_fuse to avoid SErrors).
func ReadATCFusesT6000(port int, read32 func(addr uint64) uint32) []Tunable {
	fuses, ok := atcFusesT6000[port]
	if !ok || read32 == nil {
		return nil
	}
	out := make([]Tunable, 0, len(fuses))
	for _, f := range fuses {
		lo := uint64(read32(f.addr))
		hi := uint64(read32(f.addr + 4))
		v := ((hi << 32) | lo) >> f.bit
		v &= (uint64(1) << f.length) - 1
		val := (uint32(v) << bits.TrailingZeros32(f.regMask)) & f.regMask
		out = append(out, Tunable{Off: f.regOff, Mask: f.regMask, Val: val})
	}
	return out
}

func encodeTunables(ts []Tunable) []byte {
	b := make([]byte, 0, 12*len(ts))
	for _, t := range ts {
		b = binary.BigEndian.AppendUint32(b, t.Off)
		b = binary.BigEndian.AppendUint32(b, t.Mask)
		b = binary.BigEndian.AppendUint32(b, t.Val)
	}
	return b
}

func setACIO(root *fdt.Node, f *Facts, note func(string, ...any)) {
	if len(f.ACIO) == 0 {
		return
	}
	byAddr := map[uint64]ACIOFacts{}
	for _, a := range f.ACIO {
		byAddr[a.RegBase] = a
	}
	soc := root.Find("/soc")
	if soc == nil {
		return
	}
	matched := 0
	for _, n := range soc.Children {
		if !n.Compatible("apple,t8103-usb4-acio") && !n.Compatible("apple,t6000-usb4-acio") {
			continue
		}
		regs := n.Reg()
		if len(regs) == 0 {
			continue
		}
		a, ok := byAddr[regs[0].Base]
		if !ok {
			continue
		}
		if len(a.RCTunables) > 0 {
			n.Props["apple,tunable-rc"] = encodeTunables(a.RCTunables)
		}
		for _, ch := range n.Children {
			if !ch.Compatible("apple,t8103-usb4-nhi") && !ch.Compatible("apple,t6000-usb4-nhi") {
				continue
			}
			if len(a.NHITunables) > 0 {
				ch.Props["apple,tunable-nhi"] = encodeTunables(a.NHITunables)
			}
			if len(a.DROM) > 0 {
				ch.Props["apple,thunderbolt-drom"] = append([]byte(nil), a.DROM...)
			}
		}
		matched++
	}
	if matched > 0 {
		note("acio: %d router(s) configured", matched)
	}
}

func setPCIEC(root *fdt.Node, f *Facts, note func(string, ...any)) {
	matched := 0
	for _, p := range f.PCIEC {
		n := alias(root, p.Alias)
		if n == nil || len(n.Children) == 0 {
			continue
		}
		if len(p.PortTunables) > 0 {
			n.Children[0].Props["apple,tunable"] = encodeTunables(p.PortTunables)
		}
		if len(p.Debug) > 0 {
			n.Props["apple,tunable-debug"] = encodeTunables(p.Debug)
		}
		if len(p.Fabric) > 0 {
			n.Props["apple,tunable-fabric"] = encodeTunables(p.Fabric)
		}
		if len(p.RC) > 0 {
			n.Props["apple,tunable-rc"] = encodeTunables(p.RC)
		}
		matched++
	}
	if matched > 0 {
		note("pciec: %d tunnel(s) configured", matched)
	}
}

func setATC(root *fdt.Node, f *Facts, note func(string, ...any)) {
	if len(f.ATC) == 0 {
		return
	}
	byAddr := map[uint64]ATCFacts{}
	for _, a := range f.ATC {
		byAddr[a.RegBase] = a
	}
	soc := root.Find("/soc")
	if soc == nil {
		return
	}
	matched := 0
	for _, n := range soc.Children {
		if !n.Compatible("apple,t8103-atcphy") && !n.Compatible("apple,t6000-atcphy") {
			continue
		}
		regs := n.Reg()
		if len(regs) <= 3 {
			continue
		}
		a, ok := byAddr[regs[3].Base]
		if !ok {
			continue
		}
		if len(a.Fuses) > 0 {
			n.Props["apple,tunable-common-a"] = encodeTunables(a.Fuses)
		}
		for prop, ts := range a.Tunables {
			n.Props[prop] = encodeTunables(ts)
		}
		if cb, ok := a.Tunables["apple,tunable-common-b"]; ok {
			n.Props["apple,tunable-common"] = encodeTunables(cb)
		}
		matched++
	}
	if matched > 0 {
		note("atc: %d phy(s) configured", matched)
	}
}

// ExtractTunablesFromADT collects ACIO, PCIEC, and ATC PHY tunables from the
// ADT (and optional t6000 fuse reader for ATC PHYs).
func (f *Facts) ExtractTunablesFromADT(root *adt.Node, read32 func(addr uint64) uint32) {
	armIO := root.Find("/arm-io")
	if armIO == nil {
		return
	}
	var routerUUID uint64
	if ch := root.Find("/chosen"); ch != nil {
		if u64s := adtx.U64s(ch, "unique-chip-id"); len(u64s) > 0 {
			if cid, ok := adtx.U32(ch, "chip-id"); ok {
				routerUUID = USB4RouterUUID(u64s[0], cid)
			}
		}
	}

	for _, c := range armIO.Children {
		switch {
		case strings.HasPrefix(c.Name, "acio") && len(c.Name) == 5 && c.Name[4] >= '0' && c.Name[4] <= '9':
			port := int(c.Name[4] - '0')
			addr, _, err := adtx.Reg(c, "reg", 2)
			if err != nil {
				continue
			}
			af := ACIOFacts{Port: port, RegBase: addr}
			ok := true
			for _, spec := range usb4RCTunables {
				ts, err := ParseACIOTunables(c, spec)
				if err != nil {
					ok = false
					break
				}
				af.RCTunables = append(af.RCTunables, ts...)
			}
			if !ok {
				continue
			}
			for _, spec := range usb4NHITunables {
				ts, err := ParseACIOTunables(c, spec)
				if err != nil {
					ok = false
					break
				}
				af.NHITunables = append(af.NHITunables, ts...)
			}
			if !ok {
				continue
			}
			if routerUUID != 0 {
				if raw, has := c.Prop("thunderbolt-drom"); has {
					af.DROM = PatchUSB4DROM(raw, routerUUID|uint64(port))
				}
			}
			f.ACIO = append(f.ACIO, af)

		case strings.HasPrefix(c.Name, "apciec") && len(c.Name) == 7 && c.Name[6] >= '0' && c.Name[6] <= '9':
			port := int(c.Name[6] - '0')
			pt, err := ParseACIOTunables(c, pciecPortSpec)
			if err != nil {
				continue
			}
			dbg, err := ParseACIOTunables(c, pciecSpecs[0])
			if err != nil {
				continue
			}
			fab, err := ParseACIOTunables(c, pciecSpecs[1])
			if err != nil {
				continue
			}
			rc, err := ParseACIOTunables(c, pciecSpecs[2])
			if err != nil {
				continue
			}
			f.PCIEC = append(f.PCIEC, PCIECFacts{
				Alias:        fmt.Sprintf("usb4_%d_pcie", port),
				PortTunables: pt,
				Debug:        dbg,
				Fabric:       fab,
				RC:           rc,
			})

		case strings.HasPrefix(c.Name, "atc-phy") && len(c.Name) == 8 && c.Name[7] >= '0' && c.Name[7] <= '9':
			port := int(c.Name[7] - '0')
			addr, _, err := adtx.Reg(c, "reg", 0)
			if err != nil {
				continue
			}
			byProp := map[string][]Tunable{}
			ok := true
			for _, spec := range atcTunableSpecs {
				ts, err := ParseATCTunables(c, spec)
				if err != nil {
					ok = false
					break
				}
				if len(ts) > 0 {
					byProp[spec.fdtName] = append(byProp[spec.fdtName], ts...)
				}
			}
			if !ok {
				continue
			}
			af := ATCFacts{
				Port:     port,
				RegBase:  addr,
				Tunables: byProp,
			}
			if adtx.Compatible(c, "atc-phy,t6000") {
				af.Fuses = ReadATCFusesT6000(port, read32)
			}
			f.ATC = append(f.ATC, af)
		}
	}
}
