package machw

import (
	"fmt"
	"strings"
)

var categoryTitles = map[string]string{
	"cpu":           "CPU, Timers & DVFS",
	"security":      "Security, Crypto & Hardware Isolation (IOMMUs / SEP / Touch ID)",
	"memory":        "Memory Controller",
	"storage":       "Storage & Card Reader",
	"display":       "Display & Video Output",
	"gpu":           "GPU & Neural Engine",
	"media":         "Hardware Media Codecs",
	"wireless":      "Wi-Fi & Bluetooth (Built-in)",
	"usb_tb":        "USB-C, USB4 & Thunderbolt 4",
	"input":         "Internal Keyboard, Trackpad & Backlight",
	"audio":         "Audio (Speakers, Headphone Jack, Microphones, DMA)",
	"camera":        "Camera (ISP)",
	"power_sensors": "Power Management, SMC, AOP & Sensors",
	"platform":      "Platform Buses, Interrupts & System Controllers",
}

var categoryOrder = []string{
	"security",
	"cpu",
	"memory",
	"storage",
	"display",
	"gpu",
	"media",
	"wireless",
	"usb_tb",
	"input",
	"audio",
	"camera",
	"power_sensors",
	"platform",
}

// RenderMarkdown renders the complete GitHub-friendly Markdown document from
// the SQLite mac_hardware rows and summary.
func RenderMarkdown(rows []Row, summary []CategorySummary) string {
	var b strings.Builder
	b.WriteString("# Apple MacBook Pro M1 Pro (`J316sAP` / `t6000`) — Built-in Hardware Inventory\n\n")
	b.WriteString("> **Generated from SQLite (`docs/mac/hardware.db`).** Do not edit by hand — run `godev hardware md` (or `godev hardware pull` after a native boot).\n")
	b.WriteString(">\n")
	b.WriteString("> **1-to-1 baseline:** Every built-in hardware node from this Mac's `apple,j316s` device tree (`board.dtb` mapped 1-to-1 to Apple Device Tree paths) **before any Bluetooth, USB, or SD card peripherals are plugged in**, plus built-in Apple Silicon security hardware (`SecureROM`, `iBoot/1TR`, `SEPFW`, `MCC TZ carveouts`, `SEP`, `Touch ID / Mesa`, `AES`, `SPI NOR`, `SART`, and `DART` IOMMUs).\n")
	b.WriteString(">\n")
	b.WriteString("> **Review anywhere:**\n")
	b.WriteString("> - **GitHub Docs:** this file (`docs/mac/Hardware.md`)\n")
	b.WriteString("> - **GoDeep OS:** `hw`, `hw -security`, `hw -all`, `hw -status confirmed`, `hw sync`\n")
	b.WriteString("> - **GoDeep App (macOS / Linux / Windows / iOS):** SQL tables `mac_hardware`, `mac_hardware_summary`, and `mac_hardware_security` inside `GODEEPDATA:godeep/godeep.db` (auto-updated on every native GoDeep boot)\n\n")

	// Overall totals
	var tot, conf, fail, nodrv, wont, dis, untest, secTot, testsPass, demosReady int
	for _, s := range summary {
		tot += s.Total
		conf += s.Confirmed
		fail += s.Failed
		nodrv += s.NoDriver
		wont += s.WontBuild
		dis += s.Disabled
		untest += s.Untested
		testsPass += s.TestsPassed
		demosReady += s.DemosReady
	}
	for _, r := range rows {
		if r.IsSecurity {
			secTot++
		}
	}

	b.WriteString("## Summary\n\n")
	fmt.Fprintf(&b, "**%d built-in hardware nodes** (%d security/isolation blocks): **%d confirmed natively**, %d failed, %d no driver, %d won't build (closed security), %d disabled on board, %d untested — **%d Go tests passing**, **%d human demos ready**.\n\n",
		tot, secTot, conf, fail, nodrv, wont, dis, untest, testsPass, demosReady)

	sumByCat := map[string]CategorySummary{}
	for _, s := range summary {
		sumByCat[s.Category] = s
	}
	b.WriteString("| Category | Total | ✅ Confirmed | ❌ Failed | ⬜ No driver | 🔒 Won't build | ⏸ Disabled | ◐ Untested | 🧪 Tests Pass | 🎬 Demos Ready |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, cat := range categoryOrder {
		s, ok := sumByCat[cat]
		if !ok {
			continue
		}
		title := categoryTitles[cat]
		if title == "" {
			title = cat
		}
		fmt.Fprintf(&b, "| [%s](#%s) | %d | %d | %d | %d | %d | %d | %d | %d | %d |\n",
			title, anchor(title), s.Total, s.Confirmed, s.Failed, s.NoDriver, s.WontBuild, s.Disabled, s.Untested, s.TestsPassed, s.DemosReady)
	}
	fmt.Fprintf(&b, "| **Total** | **%d** | **%d** | **%d** | **%d** | **%d** | **%d** | **%d** | **%d** | **%d** |\n\n",
		tot, conf, fail, nodrv, wont, dis, untest, testsPass, demosReady)

	// Per-category tables
	byCat := map[string][]Row{}
	for _, r := range rows {
		byCat[r.Category] = append(byCat[r.Category], r)
	}

	for _, cat := range categoryOrder {
		list := byCat[cat]
		if len(list) == 0 {
			continue
		}
		title := categoryTitles[cat]
		if title == "" {
			title = cat
		}
		fmt.Fprintf(&b, "## %s\n\n", title)
		b.WriteString("| Status | Hardware | ADT Path | FDT Path | Compatible | Reg | GoDeep Driver | Confirmed | Go Test | Human Demo | Boot State / Notes |\n")
		b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
		for _, r := range list {
			fmt.Fprintf(&b, "| %s | %s | `%s` | %s | `%s` | %s | %s | %s | %s | %s | %s |\n",
				statusBadge(r.BootStatus),
				mdEsc(r.Name),
				mdEsc(r.ADTPath),
				codeOrDash(r.FDTPath),
				mdEsc(r.Compatible),
				codeOrDash(r.RegBase),
				codeOrDash(r.GoDeepDriver),
				mdEsc(orDash(r.ConfirmedAt)),
				testBadge(r.TestStatus, r.GoTest),
				demoBadge(r.DemoStatus, r.DemoCmd),
				mdEsc(joinStateNotes(r.LastBootState, r.Notes)),
			)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func testBadge(status, name string) string {
	icon := "◐"
	switch status {
	case TestPass:
		icon = "✅"
	case TestFail:
		icon = "❌"
	case TestNotApplicable:
		icon = "—"
	}
	if name == "" {
		return icon + " " + status
	}
	return icon + " `" + mdEsc(name) + "`"
}

func demoBadge(status, cmd string) string {
	icon := "⬜"
	switch status {
	case DemoVerified:
		icon = "✅"
	case DemoReady:
		icon = "🎬"
	case DemoNotApplicable:
		icon = "—"
	}
	if cmd == "" {
		return icon + " " + status
	}
	return icon + " `" + mdEsc(cmd) + "`"
}

func statusBadge(s string) string {
	switch s {
	case StatusConfirmed:
		return "✅ confirmed"
	case StatusFailed:
		return "❌ failed"
	case StatusNoDriver:
		return "⬜ no_driver"
	case StatusWontBuild:
		return "🔒 wont_build"
	case StatusDisabled:
		return "⏸ disabled"
	case StatusUntested:
		return "◐ untested"
	case StatusStarting:
		return "⏳ starting"
	default:
		return s
	}
}

func codeOrDash(s string) string {
	if s == "" {
		return "—"
	}
	if strings.HasPrefix(s, "(") {
		return mdEsc(s)
	}
	return "`" + mdEsc(s) + "`"
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func joinStateNotes(state, notes string) string {
	switch {
	case state != "" && notes != "":
		return state + " — " + notes
	case state != "":
		return state
	case notes != "":
		return notes
	default:
		return "—"
	}
}

func mdEsc(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func anchor(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-':
			b.WriteByte('-')
		}
	}
	return b.String()
}
