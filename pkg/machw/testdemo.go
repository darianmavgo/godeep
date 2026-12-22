package machw

import (
	"context"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// TestSubpath returns the canonical Go subtest path under TestNativeHardware
// for a mac_hardware row (e.g. "gpu/soc_gpu_406400000").
func TestSubpath(r Row) string {
	return r.Category + "/" + slugify(r.ID)
}

func slugify(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSep := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			lastSep = false
		} else if !lastSep {
			b.WriteByte('_')
			lastSep = true
		}
	}
	return strings.Trim(b.String(), "_")
}

// ApplyTestAndDemo populates go_test, test_status, demo_cmd, demo_desc, and
// demo_status for every built-in hardware item so 100% of rows in mac_hardware
// track both their Go test and their human-visible proof demo.
func ApplyTestAndDemo(rows []Row) {
	for i := range rows {
		r := &rows[i]
		r.GoTest = "TestNativeHardware/" + TestSubpath(*r)
		r.TestStatus = deriveTestStatus(*r)
		cmd, desc, status := demoSpec(*r)
		r.DemoCmd = cmd
		r.DemoDesc = desc
		r.DemoStatus = status
	}
}

func deriveTestStatus(r Row) string {
	switch r.BootStatus {
	case StatusConfirmed:
		return TestPass
	case StatusFailed:
		return TestFail
	case StatusDisabled, StatusWontBuild:
		return TestNotApplicable
	default:
		return TestUntested
	}
}

func demoSpec(r Row) (cmd, desc, status string) {
	if r.BootStatus == StatusDisabled {
		return "hw -q " + r.ID, "Disabled unused silicon block on J316sAP board (verified disabled in device tree)", DemoNotApplicable
	}
	if r.DriverPolicy == PolicyWontBuildSec {
		return "hw demo security", "Closed Apple security hardware (cannot run OS driver; hw demo security shows isolation & verified boot table)", DemoNotApplicable
	}

	lowID := strings.ToLower(r.ID)
	lowCompat := strings.ToLower(r.Compatible)
	lowName := strings.ToLower(r.Name)

	switch {
	// GPU (AGX G13S)
	case strings.Contains(lowCompat, "agx") || strings.Contains(lowID, "/soc/gpu@") || strings.Contains(lowID, "mbox@406408000"):
		return "agx demo", "Renders the live 3D Capability Graph + rotating Blinn-Phong Torus-Knot using real M1 Pro AGX G13S compute shaders with live stamp counter & ms HUD", DemoReady

	// Neural Engine (ANE)
	case strings.Contains(lowCompat, "ane") || strings.Contains(lowID, "ane@") || strings.Contains(lowName, "neural engine"):
		return "hw demo ane", "Displays live Apple Neural Engine (ane0) 16-core task-queue & DART readiness status", DemoReady

	// Built-in Display & DCP IOMFB
	case r.Category == "display" && (strings.Contains(lowCompat, "dcp") || strings.Contains(lowCompat, "framebuffer") || strings.Contains(lowCompat, "panel") || strings.Contains(lowCompat, "display")):
		return "hw demo display", "Sweeps built-in Liquid Retina XDR brightness down/up via DCP IOMFB and paints full-screen RGB bars + animated gradient", DemoReady
	case r.Category == "display":
		return "hw demo display", "Inspects external display / HDMI / DP-PHY link state alongside the built-in display pattern test", DemoPlanned

	// CPU cores, timers, cpufreq
	case r.Category == "cpu":
		return "hw demo cpu", "Lights up all 10 Firestorm+Icestorm cores in parallel with live per-core utilization bars, timer ticks, and throughput readout", DemoReady

	// Memory controller
	case r.Category == "memory":
		return "hw demo memory", "Runs a live multi-core DRAM bandwidth burst and displays Go heap + MCC/SLC throughput in GB/s", DemoReady

	// Storage (Internal NVMe SSD vs SDXC)
	case strings.Contains(lowCompat, "9755") || strings.Contains(lowID, "mmc") || strings.Contains(lowName, "sdxc"):
		return "hw demo sd", "Probes the built-in GL9755 SDXC slot (mmc0) and lists files / reads sectors when an SD card is inserted", DemoReady
	case r.Category == "storage":
		return "hw demo storage", "Writes a timestamped file to /Volumes/GODEEPDATA, flushes to NVMe, reads back & verifies SHA-256 byte-for-byte with MB/s readout", DemoReady

	// Wi-Fi & Bluetooth
	case strings.Contains(lowCompat, "4433") || strings.Contains(lowName, "wi-fi"):
		return "hw demo wifi", "Scans live 2.4/5 GHz Wi-Fi SSIDs with ASCII RSSI bars, prints current IP/SSID, and pings the gateway", DemoReady
	case strings.Contains(lowCompat, "5f71") || strings.Contains(lowName, "bluetooth"):
		return "hw demo bt", "Shows live BCM4387 status, connected MX Master 3S battery/bond state, and runs a 5-second live scan of nearby devices", DemoReady
	case r.Category == "wireless":
		return "hw demo wifi", "Shows live wireless subsystem & PCIe radio state", DemoReady

	// Keyboard backlight (FPWM)
	case strings.Contains(lowCompat, "fpwm") || strings.Contains(lowCompat, "pwm-leds") || strings.Contains(lowName, "backlight"):
		return "hw demo kbdlight", "Smoothly breathes the MacBook keyboard backlight 0% -> 100% -> 0% so you visibly see every key illuminate", DemoReady

	// Internal Keyboard & Trackpad (SPI-HID)
	case r.Category == "input":
		return "hw demo input", "Interactive live keyboard & multitouch trackpad visualizer showing every keypress and pointer movement in real time", DemoReady

	// Power, SMC, Battery, Thermal, Watchdog
	case r.Category == "power_sensors":
		return "hw demo power", "Live 5-second SMC dashboard showing battery %, charger status, lid sensor, ticking wall clock, and SoC temperatures", DemoReady

	// USB-C / USB4 / Thunderbolt
	case r.Category == "usb_tb":
		return "hw demo usb", "Lists all 3 USB-C / USB4 / Thunderbolt 4 ports, PD controller cable orientation/power state, and live xHCI/ACIO devices", DemoReady

	// Audio
	case r.Category == "audio":
		return "hw demo audio", "Displays live MCA/ADMAC/CS42L84/TAS2764 audio hardware state and plays a 440 Hz test chime when audio DMA is ready", DemoPlanned

	// Camera (ISP)
	case r.Category == "camera":
		return "hw demo camera", "Shows a FaceTime HD frame on the display when isp0 returns one, and prints the ISP error when it does not", DemoPlanned

	// Media codecs
	case r.Category == "media":
		return "hw demo media", "Lists hardware AVD/AVE/JPEG/Scaler media engine device readiness and DART mappings", DemoReady

	// Security IOMMUs / Bootloader / Crypto
	case r.Category == "security":
		return "hw demo security", "Prints verified hardware isolation status: DART/SART IOMMUs active, SecureROM/iBoot/SEP boundaries, and AES status", DemoReady

	// Platform (AIC2, PMGR, SIO, PCIe, UART, GPIO, I2C, SPI, Watchdog)
	default:
		if strings.Contains(lowCompat, "wdt") || strings.Contains(lowName, "watchdog") {
			return "hw demo power", "Verifies the Apple hardware watchdog (wdt) is armed & petted live without resetting the Mac", DemoReady
		}
		return "hw demo platform", "Prints live AIC2 IRQ stats, PMGR power domains, SIO RTKit v9, PCIe root complex, and GPIO/I2C/SPI bus readiness", DemoReady
	}
}

// UpdateTestStatus persists a live test result (pass/fail/skip) for a single
// hardware row in mac_hardware.
func UpdateTestStatus(ctx context.Context, db *sqlite3.Conn, id, status string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, _, err := db.Prepare(`UPDATE mac_hardware SET test_status = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer st.Close()
	st.BindText(1, status)
	st.BindText(2, id)
	return st.Exec()
}
