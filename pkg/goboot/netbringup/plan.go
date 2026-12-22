package netbringup

import (
	"fmt"
	"strings"
)

// Stage is one step of the GoBoot net bring-up, in order.
type Stage string

const (
	StageCredentials Stage = "credentials" // wifi.conf / networks.json
	StageFirmware    Stage = "firmware"    // brcmfmac embed (make wififw)
	StageFDT         Stage = "fdt"         // builtin DTB + ADT → prepared tree
	StageSMC         Stage = "smc"         // RTKit SMC (Wi-Fi pwren GPIO)
	StagePCIe        Stage = "pcie"        // apple,t6000-pcie + T6000 bring-up
	StageWiFi        Stage = "wifi"        // brcmfmac probe + firmware boot
	StageJoin        Stage = "join"        // WPA2 join
	StageDHCP        Stage = "dhcp"        // netstack DHCP on wlan0
	StageListen      Stage = "listen"      // TCP :5650 netload
	StageTailscale   Stage = "tailscale"   // optional; not required for LAN
)

// AllStages is the LAN path order (Tailscale is listed but skipped unless
// Config.Transport says so).
func AllStages() []Stage {
	return []Stage{
		StageCredentials, StageFirmware, StageFDT, StageSMC, StagePCIe,
		StageWiFi, StageJoin, StageDHCP, StageListen, StageTailscale,
	}
}

// Blocker is something that stops a stage on this build or machine.
type Blocker struct {
	Stage   Stage
	Reason  string
	HostOK  bool // true: can be checked/fixed without the Mac
	M1Only  bool // true: only a native GoBoot boot can clear this
	Decide  bool // true: Darian must choose (credentials, transport, fw source)
}

// Plan is the assessed bring-up: which stages are ready, which block.
type Plan struct {
	Config     Config
	ConfigFrom string // where credentials came from (path or "")
	FirmwareOK bool
	Firmware   string // human summary
	TreeOK     bool
	TreeNotes  []string
	HasAPCIE   bool // apple,apcie-phy on pcie node after Prepare
	HasWifiMAC bool
	HasWifiCal bool
	Blockers   []Blocker
}

// Ready reports whether the host-checkable prerequisites for a live attempt
// are in place (credentials + firmware + FDT). Hardware stages still need the Mac.
func (p Plan) Ready() bool {
	for _, b := range p.Blockers {
		if b.Stage == StageCredentials || b.Stage == StageFirmware || b.Stage == StageFDT {
			return false
		}
	}
	return p.FirmwareOK && p.TreeOK && p.Config.SSID != ""
}

// Summary is a few console lines for GoBoot / docs.
func (p Plan) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "netbringup: transport=%s ssid=%q from %s\n", p.Config.Transport, p.Config.SSID, or(p.ConfigFrom, "none"))
	fmt.Fprintf(&b, "netbringup: firmware %s; fdt ok=%v apcie=%v wifi-mac=%v wifi-cal=%v\n",
		p.Firmware, p.TreeOK, p.HasAPCIE, p.HasWifiMAC, p.HasWifiCal)
	if len(p.TreeNotes) > 0 && len(p.TreeNotes) <= 6 {
		for _, n := range p.TreeNotes {
			fmt.Fprintf(&b, "netbringup: fdt: %s\n", n)
		}
	} else if len(p.TreeNotes) > 6 {
		fmt.Fprintf(&b, "netbringup: fdt: %d notes (first: %s)\n", len(p.TreeNotes), p.TreeNotes[0])
	}
	for _, bl := range p.Blockers {
		tag := "block"
		if bl.Decide {
			tag = "decide"
		} else if bl.M1Only {
			tag = "m1"
		} else if bl.HostOK {
			tag = "host"
		}
		fmt.Fprintf(&b, "netbringup: [%s] %s: %s\n", tag, bl.Stage, bl.Reason)
	}
	return b.String()
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Assess builds a Plan from credentials, firmware status, and an optional
// prepared tree inspection. tree may be nil when FDT prep failed.
func Assess(cfg Config, from string, fw FirmwareInfo, tree *TreeInfo) Plan {
	p := Plan{Config: cfg, ConfigFrom: from, FirmwareOK: fw.OK, Firmware: fw.String()}
	if tree != nil {
		p.TreeOK = tree.OK
		p.TreeNotes = append([]string(nil), tree.Notes...)
		p.HasAPCIE = tree.HasAPCIE
		p.HasWifiMAC = tree.HasWifiMAC
		p.HasWifiCal = tree.HasWifiCal
	}

	if cfg.SSID == "" {
		p.Blockers = append(p.Blockers, Blocker{
			Stage: StageCredentials, Decide: true, HostOK: true,
			Reason: "no SSID: put BOOTGODEEP1:godeep/wifi.conf (ssid=… passphrase=…) or godeep/wifi/networks.json on the Mac",
		})
	}
	if !fw.OK {
		p.Blockers = append(p.Blockers, Blocker{
			Stage: StageFirmware, Decide: true, HostOK: true,
			Reason: "no Wi-Fi firmware in the GoBoot image (make wififw on macOS, then make goboot); radio will probe but not boot",
		})
	}
	if tree == nil || !tree.OK {
		p.Blockers = append(p.Blockers, Blocker{
			Stage: StageFDT, HostOK: true,
			Reason: "device tree not prepared (need built-in apple,j316s DTB + ADT facts)",
		})
	} else if !tree.HasAPCIE {
		p.Blockers = append(p.Blockers, Blocker{
			Stage: StagePCIe, M1Only: true,
			Reason: "no apple,apcie-phy on pcie node: ADT lacked apcie,t6000 (m1n1 boots program the RC; pure GoBoot needs ADT tunables)",
		})
	}
	if cfg.Transport == TransportTailscale {
		p.Blockers = append(p.Blockers, Blocker{
			Stage: StageTailscale, Decide: true, HostOK: true,
			Reason: "transport=tailscale chosen but GoBoot does not start tsnet yet; use transport=lan for the first live push",
		})
	}
	// Always note M1-only stages so the console / PR are explicit.
	p.Blockers = append(p.Blockers,
		Blocker{Stage: StageSMC, M1Only: true, Reason: "SMC RTKit + Wi-Fi pwren (gP0d) only verifiable on the Mac"},
		Blocker{Stage: StagePCIe, M1Only: true, Reason: "PCIe port 0 link + DART + BCM4387 enum only on the Mac"},
		Blocker{Stage: StageWiFi, M1Only: true, Reason: "brcmfmac firmware boot / CLM / join path only on the Mac"},
		Blocker{Stage: StageDHCP, M1Only: true, Reason: "DHCP lease on wlan0 only on the Mac"},
	)
	return p
}
