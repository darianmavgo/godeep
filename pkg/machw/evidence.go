package machw

import (
	"context"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// NativeEvidence records real native Mac boot confirmations observed before the
// live SQLite updater existed (sourced strictly from GODEEPDATA:/godeep/log.txt,
// console.txt 2026-12-13 21:50, nextboot-*.txt 2026-12-08, 2026-12-05 12:37, and
// docs/progress.db). Never includes untested or simulated entries.
type NativeEvidence struct {
	ID          string
	Status      string
	ConfirmedAt string
	LastBootAt  string
	LastState   string
	Rev         string
	BootCount   int
	Notes       string
}

// KnownNativeEvidence returns confirmed/failed hardware strictly documented in
// real native Mac boots of GoDeep (2026-11-25 through 2026-12-13 21:50).
func KnownNativeEvidence() []NativeEvidence {
	const (
		b1213 = "2026-12-13 21:50"
		rev13 = "goboot-da5a9fe / goboot-4c7c839"
		b1208 = "2026-12-08 22:14"
		b1205 = "2026-12-05 12:37"
		b1126 = "2026-11-26"
		noJob = "Powered on only; needs a real driver."
	)
	out := []NativeEvidence{
		// CPUs, timers, DVFS (10 of 10 cores confirmed 12-04, 12-05, 12-13)
		{ID: "/cpus/cpu@0", Status: StatusConfirmed, ConfirmedAt: "2026-11-25", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 5},
		{ID: "/cpus/cpu@1", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10100", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10101", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10102", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10103", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10200", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10201", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10202", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/cpus/cpu@10203", Status: StatusConfirmed, ConfirmedAt: "2026-12-04 21:44", LastBootAt: b1213, LastState: "online (10 of 10 cores, smp: stable)", Rev: rev13, BootCount: 4},
		{ID: "/timer", Status: StatusConfirmed, ConfirmedAt: "2026-11-25", LastBootAt: b1213, LastState: "24 MHz ARM generic timer + WFE event stream", Rev: rev13, BootCount: 5},
		{ID: "/soc/cpufreq@210e20000", Status: StatusConfirmed, ConfirmedAt: "2026-12-13 16:32", LastBootAt: b1213, LastState: "cluster p-states set by GoBoot", Rev: rev13, BootCount: 2},
		{ID: "/soc/cpufreq@211e20000", Status: StatusConfirmed, ConfirmedAt: "2026-12-13 16:32", LastBootAt: b1213, LastState: "cluster p-states set by GoBoot", Rev: rev13, BootCount: 2},
		{ID: "/soc/cpufreq@212e20000", Status: StatusConfirmed, ConfirmedAt: "2026-12-13 16:32", LastBootAt: b1213, LastState: "cluster p-states set by GoBoot", Rev: rev13, BootCount: 2},

		// Memory & platform
		{ID: "/soc/memory-controller@200000000", Status: StatusConfirmed, ConfirmedAt: "2026-12-13 16:32", LastBootAt: b1213, LastState: "4 MCC instances + SLC enabled by GoBoot", Rev: rev13, BootCount: 2},
		{ID: "/soc/interrupt-controller@28e100000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "AIC2: 1806 IRQs, 1 die, events polled every 1ms", Rev: rev13, BootCount: 5},
		{ID: "/soc/watchdog@2922b0000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: armed 30s timeout; reboot via watchdog confirmed", Rev: rev13, BootCount: 5},
		{ID: "/soc/power-management@28e080000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "PMGR active (355 devices in GoBoot + kernel)", Rev: rev13, BootCount: 5},
		{ID: "/soc/power-management@28e580000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "PMGR east active", Rev: rev13, BootCount: 5},
		{ID: "/soc/power-management@292280000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "PMGR mini active", Rev: rev13, BootCount: 5},
		{ID: "/soc/pinctrl@39b028000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for SPI-HID keyboard/trackpad", Rev: rev13, BootCount: 5},
		{ID: "/soc/serial@39b200000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (lsdev serial@39b200000)", Rev: rev13, BootCount: 1},
		{ID: "/soc/sio@39bc00000", Status: StatusConfirmed, ConfirmedAt: "2026-12-07 20:24", LastBootAt: b1213, LastState: "ready: SIO RTKit v9 (TestRTKit pass)", Rev: rev13, BootCount: 3},
		{ID: "/soc/mbox@39bc08000", Status: StatusConfirmed, ConfirmedAt: "2026-12-07 20:24", LastBootAt: b1213, LastState: "RTKit active for sio", Rev: rev13, BootCount: 3},
		{ID: "/soc/iommu@39b004000", Status: StatusConfirmed, ConfirmedAt: "2026-12-07 20:24", LastBootAt: b1213, LastState: "active for sio", Rev: rev13, BootCount: 3},
		{ID: "/soc/iommu@39b008000", Status: StatusConfirmed, ConfirmedAt: "2026-12-07 20:24", LastBootAt: b1213, LastState: "active for sio/admac", Rev: rev13, BootCount: 3},

		// Storage (ANS2 + SART)
		{ID: "/soc/nvme@393cc0000", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "ready: APPLE SSD AP0512R; GODEEPDATA + BOOTGODEEP1 mounted; TestSQLite pass", Rev: rev13, BootCount: 4},
		{ID: "/soc/sart@393c50000", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "active for nvme0 (ANS2)", Rev: rev13, BootCount: 4},
		{ID: "/soc/mbox@38f408000", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "RTKit active for nvme0", Rev: rev13, BootCount: 4},

		// Display (DCP + simplefb + DARTs)
		{ID: "/chosen/framebuffer@0", Status: StatusConfirmed, ConfirmedAt: "2026-11-25 19:15", LastBootAt: b1213, LastState: "ready: 3456x2160 x2r10g10b10 xnufb/fbcon", Rev: rev13, BootCount: 6},
		{ID: "/soc/dcp@38bc00000", Status: StatusConfirmed, ConfirmedAt: b1208, LastBootAt: b1213, LastState: "ready: IOMFB 1.309s, 6 modes, desktop on dcp0 3456x2234", Rev: rev13, BootCount: 3},
		{ID: "/soc/dcp@38bc00000/panel", Status: StatusConfirmed, ConfirmedAt: b1208, LastBootAt: b1213, LastState: "active via dcp0 IOMFB (3456x2234@120Hz)", Rev: rev13, BootCount: 3},
		{ID: "/soc/display-subsystem", Status: StatusConfirmed, ConfirmedAt: b1208, LastBootAt: b1213, LastState: "active via dcp0", Rev: rev13, BootCount: 3},
		{ID: "/soc/mbox@38bc08000", Status: StatusConfirmed, ConfirmedAt: "2026-12-07 20:24", LastBootAt: b1213, LastState: "RTKit active for dcp0", Rev: rev13, BootCount: 3},
		{ID: "/soc/iommu@38b304000", Status: StatusConfirmed, ConfirmedAt: b1208, LastBootAt: b1213, LastState: "active: streams 0,4 on godeep tables (4 regions kept)", Rev: rev13, BootCount: 3},
		{ID: "/soc/iommu@38b30c000", Status: StatusConfirmed, ConfirmedAt: "2026-12-07 20:24", LastBootAt: b1213, LastState: "active for dcp0 coprocessor", Rev: rev13, BootCount: 3},

		// GPU & ANE
		{ID: "/soc/gpu@406400000", Status: StatusConfirmed, ConfirmedAt: "2026-12-14 12:09", LastBootAt: "2026-12-14 12:09", LastState: "ready: AGX G13S compute shaders PASS (nop 1.482ms stamp 0x300, seq32 256 words verified 1.332ms stamp 0x400)", Rev: "goboot + agx-stage4", BootCount: 4},
		{ID: "/soc/mbox@406408000", Status: StatusConfirmed, ConfirmedAt: "2026-12-14 12:09", LastBootAt: "2026-12-14 12:09", LastState: "RTKit active for gpu0 (compute doorbells + event stamps verified)", Rev: "goboot + agx-stage4", BootCount: 4},
		{ID: "/soc/ane@285c04000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready: Apple Neural Engine (16-core TQ)", Rev: rev13, BootCount: 1},
		{ID: "/soc/iommu@285800000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "active for ane0", Rev: rev13, BootCount: 1},
		{ID: "/soc/iommu@285810000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "active for ane0", Rev: rev13, BootCount: 1},
		{ID: "/soc/iommu@285820000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "active for ane0", Rev: rev13, BootCount: 1},

		// Media codecs: drivers/apple/media only powered them on (2026-12-13
		// 21:50). Its register map fits none of them and it has never run a
		// job, so they are not confirmed.
		{ID: "/soc/avd@287080000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/iommu@287010000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/video-codec@40d100000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/iommu@40d030000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/iommu@40d040000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/jpeg@409000000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/iommu@409004000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/jpeg@409008000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/iommu@40900c000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/scaler@40b000000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		{ID: "/soc/iommu@40b200000", Status: StatusUntested, LastBootAt: b1213, LastState: "powered on, no job ever run", Rev: rev13, BootCount: 1, Notes: noJob},
		// ProRes (TestProRes: decodes and encodes checked against software)
		{ID: "/soc/video-codec@311000000", Status: StatusConfirmed, ConfirmedAt: "2026-12-16 09:05", LastBootAt: "2026-12-16 09:14", LastState: "ready: TestProRes pass (36 jobs by interrupt)", Rev: "4051b163", BootCount: 2},
		{ID: "/soc/iommu@311008000", Status: StatusConfirmed, ConfirmedAt: "2026-12-16 09:05", LastBootAt: "2026-12-16 09:14", LastState: "active for prores0", Rev: "4051b163", BootCount: 2},

		// Camera (ISP) — ran natively 2026-12-13 21:50 and failed at boot stage 1
		{ID: "/soc/isp@384000000", Status: StatusFailed, LastBootAt: b1213, LastState: "failed: boot stage 1: coprocessor not in WFI (status 0x28)", Rev: rev13, Notes: "ISP driver ran natively 2026-12-13 21:50; failed stage 1 WFI check after 3 restarts."},

		// SMC & SPMI
		{ID: "/soc/smc@290400000", Status: StatusConfirmed, ConfirmedAt: "2026-12-02 22:21", LastBootAt: b1213, LastState: "ready: RTKit v12, battery/charger/lid/temps", Rev: rev13, BootCount: 4},
		{ID: "/soc/mbox@290408000", Status: StatusConfirmed, ConfirmedAt: "2026-12-02 22:21", LastBootAt: b1213, LastState: "RTKit active for smc", Rev: rev13, BootCount: 4},
		{ID: "/soc/smc@290400000/gpio", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "active via smc", Rev: rev13, BootCount: 3},
		{ID: "/soc/smc@290400000/hwmon", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "active via smc (TB0T/Ts0P/battery)", Rev: rev13, BootCount: 3},
		{ID: "/soc/smc@290400000/reboot", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "active via smc", Rev: rev13, BootCount: 3},
		{ID: "/soc/smc@290400000/rtc", Status: StatusConfirmed, ConfirmedAt: "2026-12-09 18:34", LastBootAt: b1213, LastState: "ready: smc-rtc wall clock", Rev: rev13, BootCount: 2},
		{ID: "/soc/spmi@2920a1300", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready (lsdev spmi@2920a1300)", Rev: rev13, BootCount: 4},
		{ID: "/soc/spmi@29382d300", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (lsdev spmi@29382d300)", Rev: rev13, BootCount: 1},

		// Input (SPI-HID + FPWM)
		{ID: "/soc/spi@39b10c000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for internal keyboard/trackpad", Rev: rev13, BootCount: 5},
		{ID: "/soc/spi@39b10c000/hid-transport@0", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: internal keyboard + Force Touch trackpad (121/121 CRC ok)", Rev: rev13, BootCount: 5},
		{ID: "/soc/pwm@39b030000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: keyboard backlight PWM", Rev: rev13, BootCount: 5},
		{ID: "/led-controller", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active via kbdlight (fpwm)", Rev: rev13, BootCount: 5},

		// I2C, Audio (ADMAC, MCA, CS42L84)
		{ID: "/soc/i2c@39b040000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready (USB-C PD bus)", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b044000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (left speaker bus)", Rev: rev13, BootCount: 1},
		{ID: "/soc/i2c@39b048000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (headphone codec bus)", Rev: rev13, BootCount: 1},
		{ID: "/soc/i2c@39b04c000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (right speaker bus)", Rev: rev13, BootCount: 1},
		{ID: "/soc/i2c@39b048000/codec@4b", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready: Cirrus CS42L84 identified (ID 0x42a84 rev 0x36); playback not ported", Rev: rev13, BootCount: 1},
		{ID: "/soc/dma-controller@293980000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (admac-aop)", Rev: rev13, BootCount: 1},
		{ID: "/soc/dma-controller@39b400000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (admac-sio)", Rev: rev13, BootCount: 1},
		{ID: "/soc/mca@39b600000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready (mca-switch)", Rev: rev13, BootCount: 1},
		{ID: "/soc/clock-controller@28e03c000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "active for mca", Rev: rev13, BootCount: 1},

		// USB-C / CD3217 / DWC3 / ACIO
		{ID: "/soc/i2c@39b040000/usb-pd@38", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: CD321x @0x38 (APP): unplugged", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b040000/usb-pd@38/connector", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "monitored by usb-pd@38", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b040000/usb-pd@3f", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: CD321x @0x3f (APP): unplugged", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b040000/usb-pd@3f/connector", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "monitored by usb-pd@3f", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b040000/usb-pd@3b", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: CD321x @0x3b (APP): unplugged", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b040000/usb-pd@3b/connector", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "monitored by usb-pd@3b", Rev: rev13, BootCount: 4},
		{ID: "/soc/i2c@39b040000/usb-pd@3a", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: CD321x @0x3a (MagSafe)", Rev: rev13, BootCount: 4},
		{ID: "/soc/usb@702280000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: USB-C Left Back waiting for cable", Rev: rev13, BootCount: 4},
		{ID: "/soc/iommu@702f00000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd0", Rev: rev13, BootCount: 4},
		{ID: "/soc/iommu@702f80000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd0", Rev: rev13, BootCount: 4},
		{ID: "/soc/phy@703000000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd0", Rev: rev13, BootCount: 4},
		{ID: "/soc/usb@b02280000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: USB-C Left Front waiting for cable", Rev: rev13, BootCount: 4},
		{ID: "/soc/iommu@b02f00000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd1", Rev: rev13, BootCount: 4},
		{ID: "/soc/iommu@b02f80000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd1", Rev: rev13, BootCount: 4},
		{ID: "/soc/phy@b03000000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd1", Rev: rev13, BootCount: 4},
		{ID: "/soc/usb@f02280000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "ready: USB-C Right waiting for cable", Rev: rev13, BootCount: 4},
		{ID: "/soc/iommu@f02f00000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd2", Rev: rev13, BootCount: 4},
		{ID: "/soc/iommu@f02f80000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd2", Rev: rev13, BootCount: 4},
		{ID: "/soc/phy@f03000000", Status: StatusConfirmed, ConfirmedAt: b1126, LastBootAt: b1213, LastState: "active for usb-drd2", Rev: rev13, BootCount: 4},
		{ID: "/soc/cio@701ac0000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready: acio0 (bound; awaits USB4 cable)", Rev: rev13, BootCount: 1},
		{ID: "/soc/cio@b01ac0000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready: acio1 (bound; awaits USB4 cable)", Rev: rev13, BootCount: 1},
		{ID: "/soc/cio@f01ac0000", Status: StatusConfirmed, ConfirmedAt: b1213, LastBootAt: b1213, LastState: "ready: acio2 (bound; awaits USB4 cable)", Rev: rev13, BootCount: 1},

		// Built-in PCIe, Wi-Fi, Bluetooth, SD card reader (confirmed 2026-12-05 12:37)
		{ID: "/soc/pcie@590000000", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1205, LastState: "ready: port 0 Wi-Fi/BT + port 1 SD reader enumerated", Rev: "2026-12-05", BootCount: 2},
		{ID: "/soc/iommu@581008000", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1205, LastState: "active for PCIe port 0 (Wi-Fi/BT)", Rev: "2026-12-05", BootCount: 2},
		{ID: "/soc/iommu@582008000", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1205, LastState: "active for PCIe port 1 (SD reader)", Rev: "2026-12-05", BootCount: 2},
		{ID: "/soc/pcie@590000000/pci@0,0/wifi@0,0", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1205, LastState: "ready: wlan0 joined WPA2 + DHCP (192.168.4.44/22)", Rev: "2026-12-05", BootCount: 2},
		{ID: "/soc/pcie@590000000/pci@0,0/bluetooth@0,1", Status: StatusConfirmed, ConfirmedAt: b1205, LastBootAt: b1213, LastState: "ready: bt0 BCM4387 firmware booted (BAR2 0x5c1000000)", Rev: rev13, BootCount: 2},
		{ID: "/soc/pcie@590000000/pci@1,0/mmc@0,0", Status: StatusUntested, LastBootAt: b1205, LastState: "probed: empty slot (CMD55 failed; no SD card inserted)", Rev: "2026-12-05", Notes: "Built-in GL9755 SDHCI enumerated on PCIe port 1; needs an SD card to test I/O."},
	}
	return out
}

// ApplyEvidence overlays known native evidence onto rows in memory (used when
// generating docs/mac/hardware.db).
func ApplyEvidence(rows []Row, evs []NativeEvidence) {
	byID := make(map[string]*Row, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	for _, ev := range evs {
		r, ok := byID[ev.ID]
		if !ok {
			continue
		}
		r.BootStatus = ev.Status
		if ev.ConfirmedAt != "" {
			r.ConfirmedAt = ev.ConfirmedAt
		}
		if ev.LastBootAt != "" {
			r.LastBootAt = ev.LastBootAt
		}
		if ev.LastState != "" {
			r.LastBootState = ev.LastState
		}
		if ev.Rev != "" {
			r.LastBootRev = ev.Rev
		}
		if ev.BootCount > r.BootCount {
			r.BootCount = ev.BootCount
		}
		if ev.Notes != "" {
			if r.Notes == "" {
				r.Notes = ev.Notes
			} else if !strings.Contains(r.Notes, ev.Notes) {
				r.Notes += "; " + ev.Notes
			}
		}
	}
	ApplyTestAndDemo(rows)
}

// MergeFromLiveDB pulls newer boot confirmations from a live GODEEPDATA
// godeep.db back into target (docs/mac/hardware.db).
func MergeFromLiveDB(ctx context.Context, target, src *sqlite3.Conn) (merged int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	srcRows, err := QueryRows(ctx, src, Filter{})
	if err != nil {
		return 0, err
	}
	dstRows, err := QueryRows(ctx, target, Filter{})
	if err != nil {
		return 0, err
	}
	dstByID := make(map[string]Row, len(dstRows))
	for _, r := range dstRows {
		dstByID[r.ID] = r
	}
	upd, _, err := target.Prepare(`
UPDATE mac_hardware SET
	boot_status = ?, confirmed_at = ?, last_boot_at = ?,
	last_boot_state = ?, last_boot_rev = ?, boot_count = ?
WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer upd.Close()

	for _, sr := range srcRows {
		dr, ok := dstByID[sr.ID]
		if !ok || sr.LastBootAt == "" {
			continue
		}
		if sr.LastBootAt <= dr.LastBootAt && sr.BootCount <= dr.BootCount {
			continue
		}
		conf := dr.ConfirmedAt
		if conf == "" {
			conf = sr.ConfirmedAt
		}
		bc := dr.BootCount
		if sr.BootCount > bc {
			bc = sr.BootCount
		}
		upd.Reset()
		upd.BindText(1, sr.BootStatus)
		upd.BindText(2, conf)
		upd.BindText(3, sr.LastBootAt)
		upd.BindText(4, sr.LastBootState)
		upd.BindText(5, sr.LastBootRev)
		upd.BindInt(6, bc)
		upd.BindText(7, sr.ID)
		if err := upd.Exec(); err != nil {
			return merged, err
		}
		merged++
	}
	return merged, nil
}
