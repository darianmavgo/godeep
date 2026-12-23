package machw

import (
	"fmt"
	"sort"
	"strings"

	"godeep/kernel/fdt"
)

// skipCompatibles are synthetic Linux DT plumbing nodes (fixed clocks, OPP
// tables, regulators, partition layout containers, individual PMGR bit-offset
// sub-gates, and reserved ASC firmware memory blobs) that are not distinct
// physical hardware devices in the Apple Device Tree.
var skipCompatibles = map[string]bool{
	"apple,t6000-pmgr-pwrstate":       true, // 193 Linux genpd register-bit leaves; /arm-io/pmgr is represented by the 3 PMGR blocks
	"apple,asc-mem":                   true, // reserved-memory firmware carveout ranges
	"fixed-clock":                     true,
	"operating-points-v2":             true,
	"operating-points-v2-apple-dram":  true,
	"regulator-fixed":                 true,
	"fixed-layout":                    true,
	"fixed-partitions":                true,
	"simple-bus":                      true,
	"cache":                           true,
	"u-boot,sysinfo-smbios":           true,
	"framebuffer":                     true,
	"phram":                           true,
}

// BuildFromFDT builds the complete 1-to-1 built-in hardware table for the Apple
// MacBook Pro M1 Pro (MacBookPro18,1 / J316sAP / t6000) from its FDT blob
// (board.dtb) plus the 4 Apple silicon / ADT-only security hardware blocks.
// External USB, Bluetooth, and SD card peripherals are never included.
func BuildFromFDT(dtb []byte) ([]Row, error) {
	root, err := fdt.Parse(dtb)
	if err != nil {
		return nil, fmt.Errorf("machw parse dtb: %w", err)
	}
	return BuildFromTree(root), nil
}

// BuildFromTree is BuildFromFDT for a tree that is parsed already (the one the
// Mac booted with).
func BuildFromTree(root *fdt.Node) []Row {
	var rows []Row
	seen := map[string]bool{}

	root.Walk(func(n *fdt.Node) {
		if n.Parent == nil {
			return
		}
		compats := n.Strings("compatible")
		if len(compats) == 0 {
			return
		}
		primary := compats[0]
		if skipCompatibles[primary] {
			return
		}
		// Skip dynamic /reserved-memory children; built-in hardware lives under
		// /cpus, /soc, /chosen/framebuffer, /timer, /pmu-*, /sound, /led-controller.
		if strings.HasPrefix(n.Path, "/reserved-memory/") {
			return
		}
		if seen[n.Path] {
			return
		}
		seen[n.Path] = true

		dtStatus := "okay"
		if st := n.Strings("status"); len(st) > 0 && st[0] != "" {
			dtStatus = st[0]
		}
		regBase := ""
		if regs := n.Reg(); len(regs) > 0 {
			regBase = fmt.Sprintf("%#x", regs[0].Base)
		}

		r := classifyFDTNode(n.Path, primary, strings.Join(compats, ", "), regBase, dtStatus)
		rows = append(rows, r)
	})

	// Add the 4 built-in Apple Silicon / ADT-only security hardware blocks that
	// do not appear as Linux FDT nodes (SecureROM, iBoot/1TR policy, SEPFW
	// carveout, and MCC TrustZone carveouts).
	rows = append(rows, siliconSecurityRows()...)

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Category != rows[j].Category {
			return rows[i].Category < rows[j].Category
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

func siliconSecurityRows() []Row {
	return []Row{
		{
			ID:           "/adt/securerom",
			ADTPath:      "/securerom",
			Name:         "SecureROM (BootROM / Stage 0 Root of Trust)",
			Category:     "security",
			Compatible:   "apple,securerom",
			DTStatus:     "silicon",
			IsSecurity:   true,
			DriverPolicy: PolicyWontBuildSec,
			GoDeepDriver: "(none — immutable silicon ROM)",
			BootStatus:   StatusWontBuild,
			Notes:        "Burned into M1 Pro die; verifies iBoot1 signature before any OS code runs. Closed Apple hardware.",
		},
		{
			ID:           "/adt/iboot-policy",
			ADTPath:      "/chosen/asmb",
			Name:         "iBoot1 / iBoot2 & 1TR LocalPolicy (Apple Secure Boot)",
			Category:     "security",
			Compatible:   "apple,iboot-policy",
			DTStatus:     "silicon",
			IsSecurity:   true,
			DriverPolicy: PolicyWontBuildSec,
			GoDeepDriver: "(none — Apple firmware / 1TR kmutil)",
			BootStatus:   StatusWontBuild,
			Notes:        "Enforces Permissive Security policy for the godeep APFS stub; only paired 1TR recoveryOS + owner password can modify stage 1.",
		},
		{
			ID:           "/adt/chosen/memory-map/SEPFW",
			ADTPath:      "/chosen/memory-map/SEPFW",
			Name:         "SEP Firmware Carveout (SEPFW)",
			Category:     "security",
			Compatible:   "apple,sepfw-carveout",
			DTStatus:     "silicon",
			IsSecurity:   true,
			DriverPolicy: PolicyBootloader,
			GoDeepDriver: "pkg/goboot/chainload",
			BootStatus:   StatusConfirmed,
			ConfirmedAt:  "2026-12-13 19:23",
			LastBootAt:   "2026-12-13 21:50",
			LastBootState: "preserved by GoBoot stage 1 -> stage 2 chainload",
			LastBootRev:  "goboot-da5a9fe / goboot-4c7c839",
			BootCount:    2,
			Notes:        "Signed SEP OS image in RAM; GoBoot relocates and preserves it across stage 1 -> stage 2 chainload without modifying it.",
		},
		{
			ID:           "/adt/arm-io/mcc/tz-carveouts",
			ADTPath:      "/arm-io/mcc/tz-carveouts",
			Name:         "MCC TrustZone Memory Carveouts (TZ0/TZ1/TZ2)",
			Category:     "security",
			Compatible:   "apple,mcc-tz-carveout",
			DTStatus:     "silicon",
			IsSecurity:   true,
			DriverPolicy: PolicyBootloader,
			GoDeepDriver: "pkg/goboot/mcc",
			BootStatus:   StatusConfirmed,
			ConfirmedAt:  "2026-12-13 16:32",
			LastBootAt:   "2026-12-13 21:50",
			LastBootState: "3 TZ carveouts unmapped & reserved in FDT",
			LastBootRev:  "goboot-4c7c839",
			BootCount:    3,
			Notes:        "Hardware-locked DRAM ranges protected by MCC for SEP/firmware; GoBoot reads MCC registers and unmaps them so speculative loads never fault.",
		},
	}
}

// exactMeta overrides ADT path, name, category, security flag, and driver for
// specific J316sAP FDT paths (especially DARTs, mailboxes, I2C, SPI, USB-C, and
// PCIe built-ins where multiple instances share a compatible string).
type nodeMeta struct {
	adtPath      string
	name         string
	category     string
	isSecurity   bool
	driverPolicy string
	driver       string
	notes        string
}

var pathOverrides = map[string]nodeMeta{
	// CPUs & timers
	"/cpus/cpu@0":     {adtPath: "/cpus/cpu0", name: "CPU 0 — Icestorm E-core (cluster 0)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@1":     {adtPath: "/cpus/cpu1", name: "CPU 1 — Icestorm E-core (cluster 0)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10100": {adtPath: "/cpus/cpu2", name: "CPU 2 — Firestorm P-core (cluster 1)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10101": {adtPath: "/cpus/cpu3", name: "CPU 3 — Firestorm P-core (cluster 1)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10102": {adtPath: "/cpus/cpu4", name: "CPU 4 — Firestorm P-core (cluster 1)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10103": {adtPath: "/cpus/cpu5", name: "CPU 5 — Firestorm P-core (cluster 1)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10200": {adtPath: "/cpus/cpu6", name: "CPU 6 — Firestorm P-core (cluster 2)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10201": {adtPath: "/cpus/cpu7", name: "CPU 7 — Firestorm P-core (cluster 2)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10202": {adtPath: "/cpus/cpu8", name: "CPU 8 — Firestorm P-core (cluster 2)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/cpus/cpu@10203": {adtPath: "/cpus/cpu9", name: "CPU 9 — Firestorm P-core (cluster 2)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "board/applem1/smp"},
	"/pmu-e":          {adtPath: "/cpus/pmu-e", name: "Icestorm E-core PMU", category: "cpu", driverPolicy: PolicyPlanned},
	"/pmu-p":          {adtPath: "/cpus/pmu-p", name: "Firestorm P-core PMU", category: "cpu", driverPolicy: PolicyPlanned},
	"/timer":          {adtPath: "/arm-io/timer", name: "ARMv8 Generic Timer (24 MHz)", category: "cpu", driverPolicy: PolicyBoardInit, driver: "arch/arm64"},

	// Explicit security & crypto hardware
	"/soc/sep@396400000":               {adtPath: "/arm-io/sep", name: "Secure Enclave Processor (SEP)", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — closed Apple SEP)", notes: "Dedicated security coprocessor (Keychain, FileVault, Touch ID, hardware keys). Signed/proprietary protocol; won't build."},
	"/soc/mbox@396408000":              {adtPath: "/arm-io/sep/iop-sep-nub", name: "SEP ASC Mailbox", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — closed Apple SEP)", notes: "AKF/RTKit mailbox to the Secure Enclave Processor."},
	"/soc/spi@39b108000/fingerprint@0": {adtPath: "/arm-io/spi1/mesa", name: "Touch ID Fingerprint Sensor (Mesa)", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — tied to SEP)", notes: "Biometric sensor cryptographically paired to the Secure Enclave; won't build."},
	"/soc/crypto@39b060000":            {adtPath: "/arm-io/aes", name: "Hardware AES Crypto Engine", category: "security", isSecurity: true, driverPolicy: PolicyPlanned, notes: "Dedicated AES-DMA crypto accelerator (keyslots/UID key restricted to SEP/SIO)."},
	"/soc/spi@39b104000/flash@0":       {adtPath: "/arm-io/spi0/nor-flash", name: "SPI NOR Boot & NVRAM Flash", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — read-protected boot/NVRAM)", notes: "Holds iBoot1 (LLB), Apple NVRAM, and factory calibration; never written by GoDeep."},
	"/soc/sart@393c50000":              {adtPath: "/arm-io/sart-ans", name: "SART Coastguard (ANS2 SSD DMA Filter)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/sart", notes: "Hardware DMA address-range filter guarding NVMe/ANS2 memory access."},

	// DART IOMMUs (hardware DMA isolation -> security + IOMMU)
	"/soc/iommu@285800000":             {adtPath: "/arm-io/dart-ane0", name: "DART IOMMU — ANE 0", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@285810000":             {adtPath: "/arm-io/dart-ane1", name: "DART IOMMU — ANE 1", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@285820000":             {adtPath: "/arm-io/dart-ane2", name: "DART IOMMU — ANE 2", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@287010000":             {adtPath: "/arm-io/dart-avd", name: "DART IOMMU — AVD Video Decoder (t8110)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@289304000":             {adtPath: "/arm-io/dart-dispext0", name: "DART IOMMU — DispExt0", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@28930c000":             {adtPath: "/arm-io/dart-dcpext0", name: "DART IOMMU — DCPExt0", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@28c304000":             {adtPath: "/arm-io/dart-dispext1", name: "DART IOMMU — DispExt1", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@28c30c000":             {adtPath: "/arm-io/dart-dcpext1", name: "DART IOMMU — DCPExt1", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@28e300000":             {adtPath: "/arm-io/dart-pmp", name: "DART IOMMU — PMP", category: "security", isSecurity: true, driverPolicy: PolicyPlanned},
	"/soc/iommu@293808000":             {adtPath: "/arm-io/dart-aop", name: "DART IOMMU — AOP", category: "security", isSecurity: true, driverPolicy: PolicyPlanned},
	"/soc/iommu@311008000":             {adtPath: "/arm-io/dart-prores", name: "DART IOMMU — ProRes (t8110)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@3860e8000":             {adtPath: "/arm-io/dart-isp", name: "DART IOMMU — ISP Camera (primary)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@3860f4000":             {adtPath: "/arm-io/dart-isp1", name: "DART IOMMU — ISP Camera 1", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@3860fc000":             {adtPath: "/arm-io/dart-isp2", name: "DART IOMMU — ISP Camera 2", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@38b304000":             {adtPath: "/arm-io/dart-disp0", name: "DART IOMMU — Disp0 (built-in display pipe)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart", notes: "Locked by GoBoot before kernel handoff; managed by drivers/apple/dcp + dart."},
	"/soc/iommu@38b30c000":             {adtPath: "/arm-io/dart-dcp", name: "DART IOMMU — DCP Coprocessor", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@3952c0000":             {adtPath: "/arm-io/dart-sep", name: "DART IOMMU — SEP Secure Enclave", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — closed Apple SEP)", notes: "IOMMU isolating Secure Enclave DMA."},
	"/soc/iommu@39b004000":             {adtPath: "/arm-io/dart-sio", name: "DART IOMMU — SIO (Smart I/O)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@39b008000":             {adtPath: "/arm-io/dart-sio1", name: "DART IOMMU — SIO / ADMAC", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@409004000":             {adtPath: "/arm-io/dart-jpeg0", name: "DART IOMMU — JPEG 0", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@40900c000":             {adtPath: "/arm-io/dart-jpeg1", name: "DART IOMMU — JPEG 1", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@40b200000":             {adtPath: "/arm-io/dart-scaler", name: "DART IOMMU — Video Scaler (t8110)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@40d030000":             {adtPath: "/arm-io/dart-ave0", name: "DART IOMMU — AVE Video Encoder 0", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@40d040000":             {adtPath: "/arm-io/dart-ave1", name: "DART IOMMU — AVE Video Encoder 1", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@581008000":             {adtPath: "/arm-io/dart-apcie0", name: "DART IOMMU — PCIe Port 0 (Wi-Fi/BT)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@582008000":             {adtPath: "/arm-io/dart-apcie1", name: "DART IOMMU — PCIe Port 1 (SD Reader)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@583008000":             {adtPath: "/arm-io/dart-apcie2", name: "DART IOMMU — PCIe Port 2 (unused)", category: "security", isSecurity: true, driverPolicy: PolicyDisabledBoard},
	"/soc/iommu@584008000":             {adtPath: "/arm-io/dart-apcie3", name: "DART IOMMU — PCIe Port 3 (unused)", category: "security", isSecurity: true, driverPolicy: PolicyDisabledBoard},
	"/soc/cio@701ac0000/iommu@a80000":  {adtPath: "/arm-io/dart-acio0", name: "DART IOMMU — USB4/TB4 ACIO 0 (Left Back)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/cio@b01ac0000/iommu@a80000":  {adtPath: "/arm-io/dart-acio1", name: "DART IOMMU — USB4/TB4 ACIO 1 (Left Front)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/cio@f01ac0000/iommu@a80000":  {adtPath: "/arm-io/dart-acio2", name: "DART IOMMU — USB4/TB4 ACIO 2 (Right)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@702f00000":             {adtPath: "/arm-io/dart-usb0", name: "DART IOMMU — USB-C 0 (Left Back, DWC3)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@702f80000":             {adtPath: "/arm-io/dart-usb0-1", name: "DART IOMMU — USB-C 0 (secondary)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@b02f00000":             {adtPath: "/arm-io/dart-usb1", name: "DART IOMMU — USB-C 1 (Left Front, DWC3)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@b02f80000":             {adtPath: "/arm-io/dart-usb1-1", name: "DART IOMMU — USB-C 1 (secondary)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@f02f00000":             {adtPath: "/arm-io/dart-usb2", name: "DART IOMMU — USB-C 2 (Right, DWC3)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@f02f80000":             {adtPath: "/arm-io/dart-usb2-1", name: "DART IOMMU — USB-C 2 (secondary)", category: "security", isSecurity: true, driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dart"},
	"/soc/iommu@1302f00000":            {adtPath: "/arm-io/dart-usb3", name: "DART IOMMU — USB-C 3 (HDMI port, unused)", category: "security", isSecurity: true, driverPolicy: PolicyDisabledBoard},
	"/soc/iommu@1302f80000":            {adtPath: "/arm-io/dart-usb3-1", name: "DART IOMMU — USB-C 3 secondary (unused)", category: "security", isSecurity: true, driverPolicy: PolicyDisabledBoard},
	"/soc/usb4-pcie-tunnel-0/iommu@721008000":  {adtPath: "/arm-io/dart-apciec0", name: "DART IOMMU — USB4 PCIe Tunnel 0 (t8110)", category: "security", isSecurity: true, driverPolicy: PolicyPlanned},
	"/soc/usb4-pcie-tunnel-1/iommu@b21008000":  {adtPath: "/arm-io/dart-apciec1", name: "DART IOMMU — USB4 PCIe Tunnel 1 (t8110)", category: "security", isSecurity: true, driverPolicy: PolicyPlanned},
	"/soc/usb4-pcie-tunnel-2/iommu@f21008000":  {adtPath: "/arm-io/dart-apciec2", name: "DART IOMMU — USB4 PCIe Tunnel 2 (t8110)", category: "security", isSecurity: true, driverPolicy: PolicyPlanned},
	"/soc/usb4-pcie-tunnel-3/iommu@1321008000": {adtPath: "/arm-io/dart-apciec3", name: "DART IOMMU — USB4 PCIe Tunnel 3 (unused)", category: "security", isSecurity: true, driverPolicy: PolicyDisabledBoard},

	// ASC & M3 mailboxes
	"/soc/mbox@289c08000":    {adtPath: "/arm-io/dcpext0/iop-dcpext0-nub", name: "ASC Mailbox — DCPExt0", category: "display", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mbox@28cc08000":    {adtPath: "/arm-io/dcpext1/iop-dcpext1-nub", name: "ASC Mailbox — DCPExt1", category: "display", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mbox@28ec08000":    {adtPath: "/arm-io/pmp/iop-pmp-nub", name: "ASC Mailbox — PMP (Power Mgmt Processor)", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/mbox@290408000":    {adtPath: "/arm-io/smc/iop-smc-nub", name: "ASC Mailbox — SMC", category: "power_sensors", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mbox@293408000":    {adtPath: "/arm-io/aop/iop-aop-nub", name: "ASC Mailbox — AOP (Always-On Processor)", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/mbox@38bc08000":    {adtPath: "/arm-io/dcp/iop-dcp-nub", name: "ASC Mailbox — DCP (Built-in Display)", category: "display", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mbox@38f408000":    {adtPath: "/arm-io/ans/iop-ans-nub", name: "ASC Mailbox — ANS2 Internal SSD", category: "storage", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mbox@39bc08000":    {adtPath: "/arm-io/sio/iop-sio-nub", name: "ASC Mailbox — SIO (Smart I/O)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mbox@406408000":    {adtPath: "/arm-io/sgx/iop-gfx-nub", name: "ASC Mailbox — AGX GPU", category: "gpu", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/asc"},
	"/soc/mailbox@701100000": {adtPath: "/arm-io/acio0/iop-acio0-nub", name: "M3 Mailbox — USB4/TB4 ACIO 0 (Left Back)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/mailbox@b01100000": {adtPath: "/arm-io/acio1/iop-acio1-nub", name: "M3 Mailbox — USB4/TB4 ACIO 1 (Left Front)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/mailbox@f01100000": {adtPath: "/arm-io/acio2/iop-acio2-nub", name: "M3 Mailbox — USB4/TB4 ACIO 2 (Right)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},

	// USB-C / USB4 / Thunderbolt ports
	"/soc/cio@701ac0000":             {adtPath: "/arm-io/acio0", name: "USB4 / Thunderbolt 4 Router 0 (Left Back)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/cio@701ac0000/nhi@f00000":  {adtPath: "/arm-io/acio0/nhi", name: "USB4 NHI 0 (Left Back)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/usb@702280000":             {adtPath: "/arm-io/usb-drd0", name: "USB-C DWC3 Controller 0 (Left Back)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dwc3"},
	"/soc/phy@703000000":             {adtPath: "/arm-io/atc-phy0", name: "ATC Type-C PHY 0 (Left Back)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dwc3"},
	"/soc/mux@70304c000":             {adtPath: "/arm-io/atc-phy0/crossbar", name: "Display Crossbar Mux 0 (Left Back)", category: "display", driverPolicy: PolicyPlanned},
	"/soc/cio@b01ac0000":             {adtPath: "/arm-io/acio1", name: "USB4 / Thunderbolt 4 Router 1 (Left Front)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/cio@b01ac0000/nhi@f00000":  {adtPath: "/arm-io/acio1/nhi", name: "USB4 NHI 1 (Left Front)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/usb@b02280000":             {adtPath: "/arm-io/usb-drd1", name: "USB-C DWC3 Controller 1 (Left Front)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dwc3"},
	"/soc/phy@b03000000":             {adtPath: "/arm-io/atc-phy1", name: "ATC Type-C PHY 1 (Left Front)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dwc3"},
	"/soc/mux@b0304c000":             {adtPath: "/arm-io/atc-phy1/crossbar", name: "Display Crossbar Mux 1 (Left Front)", category: "display", driverPolicy: PolicyPlanned},
	"/soc/cio@f01ac0000":             {adtPath: "/arm-io/acio2", name: "USB4 / Thunderbolt 4 Router 2 (Right)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/cio@f01ac0000/nhi@f00000":  {adtPath: "/arm-io/acio2/nhi", name: "USB4 NHI 2 (Right)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/usb@f02280000":             {adtPath: "/arm-io/usb-drd2", name: "USB-C DWC3 Controller 2 (Right)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dwc3"},
	"/soc/phy@f03000000":             {adtPath: "/arm-io/atc-phy2", name: "ATC Type-C PHY 2 (Right)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dwc3"},
	"/soc/mux@f0304c000":             {adtPath: "/arm-io/atc-phy2/crossbar", name: "Display Crossbar Mux 2 (Right)", category: "display", driverPolicy: PolicyPlanned},
	"/soc/phy@1303000000":            {adtPath: "/arm-io/atc-phy3", name: "ATC Display PHY 3 (HDMI Port)", category: "display", driverPolicy: PolicyPlanned},
	"/soc/mux@130304c000":            {adtPath: "/arm-io/atc-phy3/crossbar", name: "Display Crossbar Mux 3 (HDMI Port)", category: "display", driverPolicy: PolicyPlanned},
	"/soc/i2c@39b040000/usb-pd@38":   {adtPath: "/arm-io/i2c0/hpm0", name: "TI CD3217 USB-C PD Controller 0 (Left Back)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/cd321x"},
	"/soc/i2c@39b040000/usb-pd@3f":   {adtPath: "/arm-io/i2c0/hpm1", name: "TI CD3217 USB-C PD Controller 1 (Left Front)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/cd321x"},
	"/soc/i2c@39b040000/usb-pd@3b":   {adtPath: "/arm-io/i2c0/hpm2", name: "TI CD3217 USB-C PD Controller 2 (Right)", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/cd321x"},
	"/soc/i2c@39b040000/usb-pd@3a":   {adtPath: "/arm-io/i2c0/hpm3", name: "TI CD3217 PD Controller 3 (MagSafe 3)", category: "power_sensors", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/cd321x"},

	// Built-in PCIe devices
	"/soc/pcie@590000000":                         {adtPath: "/arm-io/apcie", name: "Apple PCIe Root Complex (Internal)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/pcie"},
	"/soc/pcie@590000000/pci@0,0/wifi@0,0":        {adtPath: "/arm-io/apcie/pci-bridge0/wlan", name: "Broadcom BCM4387 Wi-Fi 6 (802.11ax)", category: "wireless", driverPolicy: PolicyKernelDriver, driver: "drivers/broadcom/brcmfmac"},
	"/soc/pcie@590000000/pci@0,0/bluetooth@0,1":   {adtPath: "/arm-io/apcie/pci-bridge0/bluetooth", name: "Broadcom BCM4387 Bluetooth 5.0", category: "wireless", driverPolicy: PolicyKernelDriver, driver: "drivers/broadcom/btbcm"},
	"/soc/pcie@590000000/pci@1,0/mmc@0,0":         {adtPath: "/arm-io/apcie/pci-bridge1/sd-card", name: "Genesys Logic GL9755 SDXC Card Reader", category: "storage", driverPolicy: PolicyKernelDriver, driver: "drivers/sdhci"},

	// Built-in I2C & SPI buses and children
	"/soc/i2c@39b040000":                                              {adtPath: "/arm-io/i2c0", name: "I2C Bus 0 (USB-C PD / MagSafe)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/i2c"},
	"/soc/i2c@39b044000":                                              {adtPath: "/arm-io/i2c1", name: "I2C Bus 1 (Left Speakers)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/i2c"},
	"/soc/i2c@39b048000":                                              {adtPath: "/arm-io/i2c2", name: "I2C Bus 2 (Headphone Codec)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/i2c"},
	"/soc/i2c@39b04c000":                                              {adtPath: "/arm-io/i2c3", name: "I2C Bus 3 (Right Speakers)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/i2c"},
	"/soc/i2c@39b050000":                                              {adtPath: "/arm-io/i2c4", name: "I2C Bus 4 (SD Card Control)", category: "platform", driverPolicy: PolicyDisabledBoard},
	"/soc/i2c@39b054000":                                              {adtPath: "/arm-io/i2c5", name: "I2C Bus 5 (unused)", category: "platform", driverPolicy: PolicyDisabledBoard},
	"/soc/spi@39b104000":                                              {adtPath: "/arm-io/spi0", name: "SPI Bus 0 (Boot NOR Flash)", category: "platform", driverPolicy: PolicyWontBuildSec, driver: "(none — boot NOR bus)"},
	"/soc/spi@39b108000":                                              {adtPath: "/arm-io/spi1", name: "SPI Bus 1 (Touch ID Mesa)", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — Touch ID bus)"},
	"/soc/spi@39b10c000":                                              {adtPath: "/arm-io/spi3", name: "SPI Bus 3 (Internal Keyboard + Trackpad)", category: "input", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/spi"},
	"/soc/spi@39b10c000/hid-transport@0":                              {adtPath: "/arm-io/spi3/ipd", name: "Internal Keyboard & Force Touch Trackpad (SPI-HID)", category: "input", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/spihid"},
	"/soc/spi@39b110000":                                              {adtPath: "/arm-io/spi4", name: "SPI Bus 4 (DP855 TCON)", category: "display", driverPolicy: PolicyDisabledBoard},
	"/soc/spi@39b110000/panel-timing-controller@0":                    {adtPath: "/arm-io/spi4/tcon", name: "Parade DP855 Panel TCON / DP-HDMI Bridge", category: "display", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dp855"},
	"/soc/i2c@39b044000/codec@38":                                     {adtPath: "/arm-io/i2c1/audio-speaker-left-woofer-1", name: "TI TAS2764 Speaker Amp (Left Woofer 1)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/i2c@39b044000/codec@39":                                     {adtPath: "/arm-io/i2c1/audio-speaker-left-woofer-2", name: "TI TAS2764 Speaker Amp (Left Woofer 2)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/i2c@39b044000/codec@3a":                                     {adtPath: "/arm-io/i2c1/audio-speaker-left-tweeter", name: "TI TAS2764 Speaker Amp (Left Tweeter)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/i2c@39b04c000/codec@3b":                                     {adtPath: "/arm-io/i2c3/audio-speaker-right-woofer-1", name: "TI TAS2764 Speaker Amp (Right Woofer 1)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/i2c@39b04c000/codec@3c":                                     {adtPath: "/arm-io/i2c3/audio-speaker-right-woofer-2", name: "TI TAS2764 Speaker Amp (Right Woofer 2)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/i2c@39b04c000/codec@3d":                                     {adtPath: "/arm-io/i2c3/audio-speaker-right-tweeter", name: "TI TAS2764 Speaker Amp (Right Tweeter)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/i2c@39b048000/codec@4b":                                     {adtPath: "/arm-io/i2c2/audio-codec-output", name: "Cirrus Logic CS42L84 Headphone Jack Codec", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},

	// Storage, Display, GPU, Camera, Media, Audio DMA, Platform
	"/soc/nvme@393cc0000":             {adtPath: "/arm-io/ans", name: "Apple ANS2 Internal NVMe SSD (AP0512R 500 GB)", category: "storage", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/ans"},
	"/soc/dcp@38bc00000":              {adtPath: "/arm-io/dcp", name: "Display Coprocessor (DCP — Built-in XDR Panel)", category: "display", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/dcp"},
	"/soc/dcp@38bc00000/panel":        {adtPath: "/arm-io/disp0/panel", name: "Liquid Retina XDR Mini-LED Panel (3456x2234 120Hz)", category: "display", driverPolicy: PolicyCoprocSubdev, driver: "drivers/apple/dcp"},
	"/soc/dcp@289c00000":              {adtPath: "/arm-io/dcpext0", name: "External Display Coprocessor 0 (DCPExt0)", category: "display", driverPolicy: PolicyDisabledBoard},
	"/soc/dcp@28cc00000":              {adtPath: "/arm-io/dcpext1", name: "External Display Coprocessor 1 (DCPExt1)", category: "display", driverPolicy: PolicyPlanned},
	"/soc/display-subsystem":          {adtPath: "/arm-io/disp0", name: "Display Subsystem (DRM Composite)", category: "display", driverPolicy: PolicyCoprocSubdev, driver: "drivers/apple/dcp"},
	"/chosen/framebuffer@0":           {adtPath: "/chosen/framebuffer", name: "Boot Firmware Framebuffer (simplefb / xnufb)", category: "display", driverPolicy: PolicyKernelDriver, driver: "drivers/simplefb"},
	"/soc/gpu@406400000":              {adtPath: "/arm-io/sgx", name: "Apple AGX G13S GPU (16-core)", category: "gpu", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/agx"},
	"/soc/ane@285c04000":              {adtPath: "/arm-io/ane", name: "Apple Neural Engine (16-core ANE)", category: "gpu", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/ane"},
	"/soc/isp@384000000":              {adtPath: "/arm-io/isp", name: "FaceTime HD 1080p Camera ISP", category: "camera", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/isp"},
	"/soc/avd@287080000":              {adtPath: "/arm-io/avd", name: "Apple Video Decoder (AVD)", category: "media", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/avd"},
	"/soc/video-codec@40d100000":      {adtPath: "/arm-io/ave", name: "Apple Video Encoder (AVE)", category: "media", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/ave"},
	"/soc/video-codec@311000000":      {adtPath: "/arm-io/prores", name: "Apple ProRes Video Engine", category: "media", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/prores"},
	"/soc/jpeg@409000000":             {adtPath: "/arm-io/jpeg0", name: "Hardware JPEG Codec 0", category: "media", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/jpeg"},
	"/soc/jpeg@409008000":             {adtPath: "/arm-io/jpeg1", name: "Hardware JPEG Codec 1", category: "media", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/jpeg"},
	"/soc/scaler@40b000000":           {adtPath: "/arm-io/scaler", name: "Hardware Video Scaler", category: "media", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/scaler"},
	"/soc/sio@39bc00000":              {adtPath: "/arm-io/sio", name: "Smart I/O DMA Coprocessor (SIO)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/sio"},
	"/soc/smc@290400000":              {adtPath: "/arm-io/smc", name: "System Management Controller (SMC)", category: "power_sensors", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/smc"},
	"/soc/smc@290400000/gpio":         {adtPath: "/arm-io/smc/smc-gpio", name: "SMC GPIO (Wi-Fi/BT power, lid, power button)", category: "power_sensors", driverPolicy: PolicyCoprocSubdev, driver: "drivers/apple/smc"},
	"/soc/smc@290400000/reboot":       {adtPath: "/arm-io/smc/smc-reboot", name: "SMC Power-Off & Reboot", category: "power_sensors", driverPolicy: PolicyCoprocSubdev, driver: "drivers/apple/smc"},
	"/soc/smc@290400000/hwmon":        {adtPath: "/arm-io/smc/smc-tempsensor", name: "SMC Thermal, Voltage, Fan & Battery Sensors", category: "power_sensors", driverPolicy: PolicyCoprocSubdev, driver: "drivers/apple/smc"},
	"/soc/smc@290400000/rtc":          {adtPath: "/arm-io/smc/smc-rtc", name: "SMC Real-Time Clock (RTC)", category: "power_sensors", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/smc"},
	"/soc/aop@293c00000":              {adtPath: "/arm-io/aop", name: "Always-On Processor (AOP)", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/aop@293c00000/audio":        {adtPath: "/arm-io/aop/iop-aop-nub/aop-audio", name: "AOP Built-in Microphone Array (PDM)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/aop@293c00000/als":          {adtPath: "/arm-io/aop/iop-aop-nub/als", name: "AOP Ambient Light Sensor (ALS)", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/aop@293c00000/las":          {adtPath: "/arm-io/aop/iop-aop-nub/las", name: "AOP Lid Angle Sensor (LAS)", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/aop@293c00000/accel":        {adtPath: "/arm-io/aop/iop-aop-nub/accel", name: "AOP Accelerometer", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/aop@293c00000/gyro":         {adtPath: "/arm-io/aop/iop-aop-nub/gyro", name: "AOP Gyroscope", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/dma-controller@293980000":   {adtPath: "/arm-io/admac-aop", name: "Audio DMA Controller (AOP)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/admac"},
	"/soc/dma-controller@39b400000":   {adtPath: "/arm-io/admac-sio", name: "Audio DMA Controller (SIO)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/admac"},
	"/soc/mca@39b600000":              {adtPath: "/arm-io/mca-switch", name: "Multi-Channel Audio (MCA I2S/TDM)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/mca"},
	"/sound":                          {adtPath: "/arm-io/mca-switch/sound", name: "MacBook Pro Audio Card (6 Speakers + Jack + Mics)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/audio"},
	"/soc/interrupt-controller@28e100000": {adtPath: "/arm-io/aic", name: "Apple Interrupt Controller v2 (AIC2)", category: "platform", driverPolicy: PolicyBoardInit, driver: "drivers/apple/aic"},
	"/soc/timer@28e148000":            {adtPath: "/arm-io/aic-timebase", name: "AIC2 Timebase", category: "platform", driverPolicy: PolicyPlanned},
	"/soc/memory-controller@200000000": {adtPath: "/arm-io/mcc", name: "Memory Cache Controller (MCC / 16 GB LPDDR5 + SLC)", category: "memory", driverPolicy: PolicyBootloader, driver: "pkg/goboot/mcc"},
	"/soc/watchdog@2922b0000":         {adtPath: "/arm-io/wdt", name: "Apple Watchdog Timer (WDT)", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/wdt"},
	"/soc/pwm@39b030000":              {adtPath: "/arm-io/pwm0", name: "Keyboard Backlight PWM Controller (FPWM)", category: "input", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/fpwm"},
	"/led-controller":                 {adtPath: "/arm-io/pwm0/kbd-backlight", name: "Keyboard Backlight LED", category: "input", driverPolicy: PolicyCoprocSubdev, driver: "drivers/apple/fpwm"},
	"/soc/serial@39b200000":           {adtPath: "/arm-io/uart0", name: "Samsung Debug UART 0", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/uart"},
	"/soc/serial@29252c000":           {adtPath: "/arm-io/dockchannel-uart", name: "DockChannel Debug UART", category: "platform", driverPolicy: PolicyPlanned},
	"/soc/power-management@28e080000": {adtPath: "/arm-io/pmgr", name: "Power Manager (PMGR — Main SoC Domains)", category: "power_sensors", driverPolicy: PolicyBoardInit, driver: "drivers/apple/pmgr"},
	"/soc/power-management@28e580000": {adtPath: "/arm-io/pmgr-east", name: "Power Manager (PMGR — East/Media Domains)", category: "power_sensors", driverPolicy: PolicyBoardInit, driver: "drivers/apple/pmgr"},
	"/soc/power-management@292280000": {adtPath: "/arm-io/pmgr-mini", name: "Power Manager (PMGR-Mini — Always-On Domains)", category: "power_sensors", driverPolicy: PolicyBoardInit, driver: "drivers/apple/pmgr"},
	"/soc/power-management@28e20c000": {adtPath: "/arm-io/pmgr/misc", name: "PMGR Misc Control", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/power-management@28e080000/reset-controller@1a034": {adtPath: "/arm-io/pmgr/cio-reset", name: "USB4/ACIO Reset Controller", category: "usb_tb", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/acio"},
	"/soc/pinctrl@290820000":          {adtPath: "/arm-io/gpio-smc", name: "GPIO / Pinctrl — SMC Bank", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/gpio"},
	"/soc/pinctrl@2921f0000":          {adtPath: "/arm-io/gpio-nub", name: "GPIO / Pinctrl — Nub (Always-On) Bank", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/gpio"},
	"/soc/pinctrl@293820000":          {adtPath: "/arm-io/gpio-aop", name: "GPIO / Pinctrl — AOP Bank", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/gpio"},
	"/soc/pinctrl@39b028000":          {adtPath: "/arm-io/gpio", name: "GPIO / Pinctrl — Main SoC Bank", category: "platform", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/gpio"},
	"/soc/clock-controller@28e03c000": {adtPath: "/arm-io/nco", name: "Numerically Controlled Oscillators (NCO Audio Clocks)", category: "audio", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/mca"},
	"/soc/spmi@2920a1300":             {adtPath: "/arm-io/nub-spmi0", name: "SPMI Bus 0 (Primary PMIC)", category: "power_sensors", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/spmi"},
	"/soc/spmi@2920a1300/pmic@f":      {adtPath: "/arm-io/nub-spmi0/spmi-pmu", name: "Apple Maverick Primary PMIC", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/spmi@2920a1300/pmic@f/rtc":  {adtPath: "/arm-io/nub-spmi0/spmi-pmu/rtc", name: "PMIC Hardware RTC", category: "power_sensors", driverPolicy: PolicyPlanned},
	"/soc/spmi@29382d300":             {adtPath: "/arm-io/aop-spmi1", name: "SPMI Bus (AOP / Stockholm NFC)", category: "power_sensors", driverPolicy: PolicyKernelDriver, driver: "drivers/apple/spmi"},
	"/soc/spmi@29382d300/nfc@c":       {adtPath: "/arm-io/aop-spmi1/stockholm", name: "Stockholm NFC / Apple Pay Secure Element Controller", category: "security", isSecurity: true, driverPolicy: PolicyWontBuildSec, driver: "(none — closed Apple NFC/SE)", notes: "Secure Element / NFC controller on AOP SPMI bus."},
	"/soc/cpufreq@210e20000":          {adtPath: "/arm-io/cpu-cpufreq0", name: "CPU Cluster 0 DVFS (Icestorm E-cores)", category: "cpu", driverPolicy: PolicyBootloader, driver: "pkg/goboot/cpufreq"},
	"/soc/cpufreq@211e20000":          {adtPath: "/arm-io/cpu-cpufreq1", name: "CPU Cluster 1 DVFS (Firestorm P-cores 0-3)", category: "cpu", driverPolicy: PolicyBootloader, driver: "pkg/goboot/cpufreq"},
	"/soc/cpufreq@212e20000":          {adtPath: "/arm-io/cpu-cpufreq2", name: "CPU Cluster 2 DVFS (Firestorm P-cores 4-7)", category: "cpu", driverPolicy: PolicyBootloader, driver: "pkg/goboot/cpufreq"},
}

func classifyFDTNode(fdtPath, compat, allCompats, regBase, dtStatus string) Row {
	r := Row{
		ID:             fdtPath,
		FDTPath:        fdtPath,
		ADTPath:        defaultADTPath(fdtPath),
		Name:           defaultName(fdtPath, compat),
		Category:       defaultCategory(compat),
		Compatible:     compat,
		AllCompatibles: allCompats,
		RegBase:        regBase,
		DTStatus:       dtStatus,
		DriverPolicy:   PolicyPlanned,
		BootStatus:     StatusNoDriver,
	}

	if m, ok := pathOverrides[fdtPath]; ok {
		if m.adtPath != "" {
			r.ADTPath = m.adtPath
		}
		if m.name != "" {
			r.Name = m.name
		}
		if m.category != "" {
			r.Category = m.category
		}
		r.IsSecurity = m.isSecurity
		if m.driverPolicy != "" {
			r.DriverPolicy = m.driverPolicy
		}
		if m.driver != "" {
			r.GoDeepDriver = m.driver
		}
		if m.notes != "" {
			r.Notes = m.notes
		}
	} else {
		// Category/driver defaults by compatible for remaining nodes
		switch compat {
		case "apple,t6000-pmp-v2-report":
			r.ADTPath = "/arm-io/pmp"
			r.Name = "PMP v2 Power/Clock Report Controller"
			r.Category = "power_sensors"
		case "apple,t6000-pmp-v2-report-entry":
			r.ADTPath = "/arm-io/pmp/" + baseName(fdtPath)
			r.Name = "PMP v2 Report Entry (" + baseName(fdtPath) + ")"
			r.Category = "power_sensors"
			r.DriverPolicy = PolicyBoardInit
			r.GoDeepDriver = "drivers/apple/pmgr"
		case "apple,t6000-pmp-v2":
			r.ADTPath = "/arm-io/pmp-coproc"
			r.Name = "Power Management Processor (PMP v2)"
			r.Category = "power_sensors"
		case "apple,t6000-pciec":
			r.Name = "USB4 PCIe Tunnel Controller (" + parentName(fdtPath) + ")"
			r.Category = "usb_tb"
		case "apple,t6000-pciec-piodma":
			r.Name = "USB4 PCIe Tunnel PIODMA (" + regBase + ")"
			r.Category = "usb_tb"
		case "apple,t6000-dpin":
			r.Name = "DisplayPort Input Tunnel (" + regBase + ")"
			r.Category = "display"
		case "apple,t6000-dpaudio":
			r.Name = "DisplayPort Audio Controller (" + regBase + ")"
			r.Category = "audio"
		case "usb-c-connector":
			r.Name = "USB-C Physical Receptacle (" + parentName(fdtPath) + ")"
			r.Category = "usb_tb"
			r.DriverPolicy = PolicyCoprocSubdev
			r.GoDeepDriver = "drivers/apple/cd321x"
		case "ti,tmp103":
			r.Name = "TI TMP103 Display Temperature Sensor (" + baseName(fdtPath) + ")"
			r.Category = "power_sensors"
			r.DriverPolicy = PolicyKernelDriver
			r.GoDeepDriver = "drivers/apple/tmp103"
		case "apple,t6000-spmi", "apple,monaco-pmic", "apple,maverick-pmic", "apple,t6000-viper-spmi", "apple,t6000-battery-monitor", "apple,t6000-spmi-monitor":
			r.Category = "power_sensors"
		case "apple,t6000-wifibt-pmu", "apple,t6000-uwb-pmu":
			r.Category = "wireless"
		case "apple,t6000-sd-card-control":
			r.Name = "SD Card Power Control"
			r.Category = "storage"
		case "apple,t6000-ane-dma":
			r.Name = "ANE DMA Engine"
			r.Category = "gpu"
		case "apple,t6000-ave-dma":
			r.Name = "AVE Video Encoder DMA Engine"
			r.Category = "media"
		case "apple,t6000-dwi":
			r.Name = "DWI Power/Voltage Bus Controller"
			r.Category = "power_sensors"
		case "apple,t6000-event-log":
			r.Name = "SoC Hardware Event Log"
			r.Category = "platform"
		case "apple,t6000-error-handler":
			r.Name = "SoC Fabric Error Handler"
			r.Category = "platform"
		case "apple,t6000-pwm":
			r.Name = "Timer PWM Controller"
			r.Category = "platform"
		case "apple,t6000-pmgr-clocks":
			r.Name = "PMGR Clock Controller"
			r.Category = "power_sensors"
		}
	}

	if dtStatus == "disabled" && r.DriverPolicy != PolicyWontBuildSec {
		// Exception: /chosen/framebuffer@0 starts disabled in unpatched board.dtb
		// and GoBoot enables it at boot; /soc/iommu@38b304000 (dart-disp0) is
		// likewise enabled by GoBoot's setDisplay.
		if fdtPath != "/chosen/framebuffer@0" && fdtPath != "/soc/iommu@38b304000" {
			r.BootStatus = StatusDisabled
			if r.DriverPolicy == PolicyPlanned {
				r.DriverPolicy = PolicyDisabledBoard
			}
		}
	}
	if r.DriverPolicy == PolicyWontBuildSec {
		r.BootStatus = StatusWontBuild
	}
	return r
}

func defaultADTPath(fdtPath string) string {
	if strings.HasPrefix(fdtPath, "/soc/") {
		return "/arm-io/" + strings.TrimPrefix(fdtPath, "/soc/")
	}
	return fdtPath
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func parentName(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return ""
	}
	return baseName(p[:i])
}

func defaultName(fdtPath, compat string) string {
	return baseName(fdtPath) + " (" + compat + ")"
}

func defaultCategory(compat string) string {
	switch {
	case strings.Contains(compat, "firestorm") || strings.Contains(compat, "icestorm") || strings.Contains(compat, "timer") || strings.Contains(compat, "cpufreq"):
		return "cpu"
	case strings.Contains(compat, "sep") || strings.Contains(compat, "mesa") || strings.Contains(compat, "aes") || strings.Contains(compat, "dart") || strings.Contains(compat, "sart") || strings.Contains(compat, "spi-nor"):
		return "security"
	case strings.Contains(compat, "mcc"):
		return "memory"
	case strings.Contains(compat, "nvme") || strings.Contains(compat, "9755") || strings.Contains(compat, "sd-card"):
		return "storage"
	case strings.Contains(compat, "dcp") || strings.Contains(compat, "display") || strings.Contains(compat, "panel") || strings.Contains(compat, "framebuffer") || strings.Contains(compat, "dp855") || strings.Contains(compat, "dpin"):
		return "display"
	case strings.Contains(compat, "agx") || strings.Contains(compat, "ane"):
		return "gpu"
	case strings.Contains(compat, "avd") || strings.Contains(compat, "ave") || strings.Contains(compat, "jpeg") || strings.Contains(compat, "scaler") || strings.Contains(compat, "prores"):
		return "media"
	case strings.Contains(compat, "4433") || strings.Contains(compat, "5f71") || strings.Contains(compat, "wifibt") || strings.Contains(compat, "uwb"):
		return "wireless"
	case strings.Contains(compat, "usb") || strings.Contains(compat, "acio") || strings.Contains(compat, "atcphy") || strings.Contains(compat, "dwc3") || strings.Contains(compat, "cd321") || strings.Contains(compat, "pciec"):
		return "usb_tb"
	case strings.Contains(compat, "spi-hid") || strings.Contains(compat, "fpwm") || strings.Contains(compat, "pwm-leds"):
		return "input"
	case strings.Contains(compat, "audio") || strings.Contains(compat, "mca") || strings.Contains(compat, "admac") || strings.Contains(compat, "cs42l84") || strings.Contains(compat, "sn012776") || strings.Contains(compat, "nco"):
		return "audio"
	case strings.Contains(compat, "isp"):
		return "camera"
	case strings.Contains(compat, "smc") || strings.Contains(compat, "pmgr") || strings.Contains(compat, "pmp") || strings.Contains(compat, "spmi") || strings.Contains(compat, "pmic") || strings.Contains(compat, "aop") || strings.Contains(compat, "tmp103") || strings.Contains(compat, "battery"):
		return "power_sensors"
	default:
		return "platform"
	}
}
