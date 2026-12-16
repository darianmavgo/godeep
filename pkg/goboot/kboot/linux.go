package kboot

import (
	"fmt"
	"strings"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/pkg/goboot/adtx"
)

// SMBIOSFacts holds the hardware identity strings from the ADT root for
// /smbios/smbios/{system,baseboard,chassis} (m1n1 dt_set_smbios).
type SMBIOSFacts struct {
	Manufacturer string
	Model        string
	Serial       string
	TargetType   string
}

// SEPFacts holds the Secure Enclave firmware region and boot-object manifests
// (m1n1 dt_set_sep).
type SEPFacts struct {
	Base, Size    uint64
	LocalPolicy   []byte // /chosen/boot-object-manifests lpol bytes
	IBootManifest []byte // /chosen/boot-object-manifests ibot bytes
}

// PMPFacts holds the PMP board/DRAM identity and tunables from
// /arm-io/pmp/iop-pmp-nub (m1n1 dt_set_pmp).
type PMPFacts struct {
	Valid        bool
	BoardID      uint32
	DRAMVendorID uint32
	DRAMCapacity uint32 // 0xffffffff if absent
	Tunables     []PMPTunable
}

// PMPTunable is one property copied from /arm-io/pmp/iop-pmp-nub to
// apple,tunable-<Name> on the FDT pmp node.
type PMPTunable struct {
	Name  string
	Value []byte
}

// NVRAMFacts holds the SPI NOR NVRAM partition range from
// /arm-io/spi1/spinor/anvram (m1n1 dt_set_nvram).
type NVRAMFacts struct {
	Start, Size uint64
}

// HID keyboard country codes (m1n1 src/keyboard_types.h).
const (
	layoutANSI = 33
	layoutISO  = 13
	layoutJIS  = 15
)

var keyboardTypes = [...]uint32{
	layoutISO,  // 0: Unknown
	layoutISO,  // 1: German
	layoutISO,  // 2: French
	layoutJIS,  // 3: Japanese
	layoutISO,  // 4: US International
	layoutANSI, // 5: U.S.
	layoutISO,  // 6: British
	layoutISO,  // 7: Spanish - ISO
	layoutISO,  // 8: Swedish - Pro
	layoutISO,  // 9: Italian - Pro
	layoutISO,  // 10: Canadian - CSA
	layoutANSI, // 11: Simplified Chinese
	layoutISO,  // 12: Danish
	layoutISO,  // 13: Belgian
	layoutISO,  // 14: Norwegian
	layoutANSI, // 15: 2SetHangul
	layoutISO,  // 16: Dutch
	layoutISO,  // 17: Swiss Multilingual
	layoutANSI, // 18: Zhuyin Bopomofo
	layoutISO,  // 19: Arabic
	layoutISO,  // 20: Bulgarian
	layoutISO,  // 21: Croatian
	layoutISO,  // 22: Czech
	layoutISO,  // 23: Greek
	layoutISO,  // 24: Hebrew
	layoutISO,  // 25: Icelandic
	layoutISO,  // 26: Hungarian
	layoutISO,  // 27: Polish
	layoutISO,  // 28: Portuguese
	layoutISO,  // 29: Persian
	layoutISO,  // 30: Romanian
	layoutISO,  // 31: Russian
	layoutISO,  // 32: Slovak
	layoutANSI, // 33: Thai
	layoutISO,  // 34: Turkish-QWERTY-PC
	layoutISO,  // 35: Turkish
	layoutISO,  // 36: Ukrainian
	layoutISO,  // 37: Turkish-Standard
	layoutISO,  // 38: Latin America
}

var excludedPMPProps = map[string]bool{
	"compatible":      true,
	"AAPL,phandle":    true,
	"region-base":     true,
	"region-size":     true,
	"segment-names":   true,
	"segment-ranges":  true,
	"pre-loaded":      true,
	"firmware-name":   true,
	"dram-capacity":   true,
	"coredump-enable": true,
	"name":            true,
}

func (f *Facts) linuxFromADT(root *adt.Node) {
	// SMBIOS identity from ADT root (m1n1 dt_set_smbios).
	f.SMBIOS = SMBIOSFacts{
		Manufacturer: adtx.Str(root, "manufacturer"),
		Model:        adtx.Str(root, "model"),
		Serial:       f.Serial,
		TargetType:   adtx.Str(root, "target-type"),
	}

	// Keyboard layout calibration (m1n1 dt_set_ipd).
	ipd := root.Find("/arm-io/spi3/ipd")
	if ipd == nil {
		ipd = root.Find("/arm-io/dockchannel-mtp/mtp-transport/keyboard")
	}
	if ipd != nil {
		if kl, ok := ipd.Prop("kblang-calibration"); ok && len(kl) >= 2 {
			f.KblangCode = uint32(kl[1])
			f.HasKblang = true
		}
	}

	// SEP firmware memory region (m1n1 dt_set_sep). Manifest bytes (lpol, ibot)
	// live at physical addresses recorded in /chosen/boot-object-manifests and
	// are copied in cmd/goboot/kboot_hw.go.
	if mm := root.Find("/chosen/memory-map"); mm != nil {
		if sep := adtx.U64s(mm, "SEPFW"); len(sep) >= 2 && sep[0] != 0 && sep[1] != 0 {
			f.SEP.Base, f.SEP.Size = sep[0], sep[1]
		}
	}

	f.motionCalFromADT(root)

	// PMP tunables (m1n1 dt_set_pmp).
	if chosen := root.Find("/chosen"); chosen != nil {
		if pmp := root.Find("/arm-io/pmp/iop-pmp-nub"); pmp != nil {
			boardID, ok1 := adtx.U32(chosen, "board-id")
			vendorID, ok2 := adtx.U32(chosen, "dram-vendor-id")
			if ok1 && ok2 {
				pf := PMPFacts{
					Valid:        true,
					BoardID:      boardID,
					DRAMVendorID: vendorID,
					DRAMCapacity: 0xffffffff,
				}
				if capVal, ok := adtx.U32(pmp, "dram-capacity"); ok {
					pf.DRAMCapacity = capVal
				}
				for _, prop := range pmp.Props {
					if excludedPMPProps[prop.Name] {
						continue
					}
					pf.Tunables = append(pf.Tunables, PMPTunable{
						Name:  prop.Name,
						Value: append([]byte(nil), prop.Value...),
					})
				}
				f.PMP = pf
			}
		}
	}

	// SPI NOR NVRAM partition (m1n1 dt_set_nvram).
	if nv := root.Find("/arm-io/spi1/spinor/anvram"); nv != nil {
		if start, size, err := adtx.Reg(nv, "reg", 0); err == nil {
			f.NVRAM = NVRAMFacts{Start: start, Size: size}
		}
	}
}

func addChild(parent *fdt.Node, name string) *fdt.Node {
	for _, c := range parent.Children {
		if c.Name == name {
			return c
		}
	}
	p := parent.Path
	if p == "" || p == "/" {
		p = "/" + name
	} else {
		p = p + "/" + name
	}
	n := &fdt.Node{Name: name, Path: p, Parent: parent, Props: map[string][]byte{}}
	parent.Children = append(parent.Children, n)
	return n
}

// setSMBIOS adds /smbios/smbios/{system,baseboard,chassis} (m1n1 dt_set_smbios).
func setSMBIOS(root *fdt.Node, f *Facts, note func(string, ...any)) {
	s := f.SMBIOS
	if s.Manufacturer == "" || s.Model == "" || s.Serial == "" || s.TargetType == "" {
		return
	}
	top := addChild(root, "smbios")
	top.Props["compatible"] = str("u-boot,sysinfo-smbios")
	sm := addChild(top, "smbios")

	sys := addChild(sm, "system")
	sys.Props["manufacturer"] = str(s.Manufacturer)
	sys.Props["product"] = str(s.Model)
	sys.Props["serial"] = str(s.Serial)

	bb := addChild(sm, "baseboard")
	bb.Props["manufacturer"] = str(s.Manufacturer)
	bb.Props["product"] = str(s.TargetType)

	ch := addChild(sm, "chassis")
	ch.Props["manufacturer"] = str(s.Manufacturer)
	enclosure := uint32(0x02)
	switch strings.TrimRight(string(root.Props["chassis-type"]), "\x00") {
	case "desktop":
		enclosure = 0x03
	case "laptop":
		enclosure = 0x09
	case "all-in-one":
		enclosure = 0x0d
	case "server":
		enclosure = 0x11
	}
	ch.Props["chassis-type"] = u32be(enclosure)
	note("smbios: %s %s (%s, chassis %#x)", s.Manufacturer, s.Model, s.TargetType, enclosure)
}

// setIPD writes /chosen/asahi,kblang-code and keyboard layout properties
// (m1n1 dt_set_ipd).
func setIPD(root *fdt.Node, f *Facts, note func(string, ...any)) {
	if !f.HasKblang {
		return
	}
	if ch := root.Find("/chosen"); ch != nil {
		ch.Props["asahi,kblang-code"] = u32be(f.KblangCode)
	}
	kb := alias(root, "keyboard")
	if kb == nil {
		return
	}
	kb.Props["apple,keyboard-layout-id"] = u32be(f.KblangCode)
	if int(f.KblangCode) < len(keyboardTypes) {
		kb.Props["hid-country-code"] = u32be(keyboardTypes[f.KblangCode])
	}
	note("keyboard: kblang=%d", f.KblangCode)
}

// setSEP reserves SEPFW and attaches manifests to the sep node (m1n1 dt_set_sep).
func setSEP(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	if f.SEP.Base == 0 || f.SEP.Size == 0 {
		return nil
	}
	sep := alias(root, "sep")
	if sep == nil {
		return nil
	}
	mn, err := getOrAddReservedMem(root, "sep-firmware", "apple,asc-mem", false, f.SEP.Base, f.SEP.Size)
	if err != nil {
		return err
	}
	appendMemRegion(sep, ensurePhandle(root, mn), "sepfw")
	if len(f.SEP.LocalPolicy) > 0 {
		sep.Props["local-policy-manifest"] = append([]byte(nil), f.SEP.LocalPolicy...)
	}
	if len(f.SEP.IBootManifest) > 0 {
		sep.Props["iboot-manifest"] = append([]byte(nil), f.SEP.IBootManifest...)
	}
	note("sep: firmware %#x (%d KB), lpol=%d ibot=%d", f.SEP.Base, f.SEP.Size/1024, len(f.SEP.LocalPolicy), len(f.SEP.IBootManifest))
	return nil
}

// setPMP writes board/DRAM identity and tunables to the pmp node (m1n1 dt_set_pmp).
func setPMP(root *fdt.Node, f *Facts, note func(string, ...any)) {
	if !f.PMP.Valid {
		return
	}
	pmp := alias(root, "pmp")
	if pmp == nil {
		return
	}
	pmp.Props["apple,board-id"] = u32be(f.PMP.BoardID)
	pmp.Props["apple,dram-vendor-id"] = u32be(f.PMP.DRAMVendorID)
	if f.PMP.DRAMCapacity != 0xffffffff {
		pmp.Props["apple,dram-capacity"] = u32be(f.PMP.DRAMCapacity)
	}
	for _, t := range f.PMP.Tunables {
		pmp.Props["apple,tunable-"+t.Name] = append([]byte(nil), t.Value...)
	}
	pmp.Props["status"] = str("okay")
	note("pmp: board=%#x dram-vendor=%#x (%d tunables)", f.PMP.BoardID, f.PMP.DRAMVendorID, len(f.PMP.Tunables))
}

// MotionCal is one calibration property of the AOP's accelerometer or
// gyroscope.
type MotionCal struct {
	Sensor, Prop string
	Value        []byte
}

// motionCalFromADT reads the factory calibration without which the AOP's
// accelerometer and gyroscope send no reports (Aurora m1n1
// dt_set_aop_motion_cal).
func (f *Facts) motionCalFromADT(root *adt.Node) {
	for _, sensor := range []string{"accel", "gyro"} {
		n := root.Find("/arm-io/aop/iop-aop-nub/" + sensor)
		if n == nil {
			continue
		}
		for _, p := range [][2]string{
			{"range-intr-cal", "apple,range-intrinsic-cal"},
			{"nominal-extr-cal", "apple,nominal-extrinsic-cal"},
			{"range-extr-cal", "apple,range-extrinsic-cal"},
		} {
			if v, ok := n.Prop(sensor + "-" + p[0]); ok && len(v) > 0 {
				f.MotionCal = append(f.MotionCal, MotionCal{sensor, p[1], append([]byte(nil), v...)})
			}
		}
	}
}

// setMotionCal copies it to the aop node's accel and gyro children.
func setMotionCal(root *fdt.Node, f *Facts, note func(string, ...any)) {
	nodes := map[string]*fdt.Node{}
	root.Walk(func(n *fdt.Node) {
		for _, sensor := range []string{"accel", "gyro"} {
			if n.Compatible("apple,aop-" + sensor) {
				nodes[sensor] = n
			}
		}
	})
	set := 0
	for _, c := range f.MotionCal {
		if n := nodes[c.Sensor]; n != nil {
			n.Props[c.Prop] = append([]byte(nil), c.Value...)
			set++
		}
	}
	if len(f.MotionCal) > 0 {
		note("aop: %d of %d motion calibration properties", set, len(f.MotionCal))
	}
}

// setNVRAM enables the SPI NOR NVRAM partition node (m1n1 dt_set_nvram).
func setNVRAM(root *fdt.Node, f *Facts, note func(string, ...any)) {
	const (
		nvramStart   = 0x700000
		nvramMaxSize = 1 << 20
	)
	if f.NVRAM.Start != nvramStart || f.NVRAM.Size == 0 || f.NVRAM.Size > nvramMaxSize {
		return
	}
	nv := alias(root, "nvram")
	if nv == nil {
		return
	}
	nv.Props["reg"] = u32be(uint32(f.NVRAM.Start), uint32(f.NVRAM.Size))
	nv.Props["status"] = str("okay")
	note("nvram: %#x+%#x enabled", f.NVRAM.Start, f.NVRAM.Size)
}

// setADTPhram exposes the live ADT as a /reserved-memory phram node labeled "adt"
// (m1n1 dt_setup_mtd_phram) so Linux userspace can read /dev/mtd* for diagnostics.
func setADTPhram(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	if f.ADTPhys == 0 || f.ADTSize == 0 {
		return nil
	}
	sz := alignUp(f.ADTSize, page16K)
	name := fmt.Sprintf("flash@%x", f.ADTPhys)
	mn, err := getOrAddReservedMem(root, name, "phram", false, f.ADTPhys, sz)
	if err != nil {
		return err
	}
	mn.Props["label"] = str("adt")
	note("mtd: adt phram %#x+%#x", f.ADTPhys, sz)
	return nil
}
