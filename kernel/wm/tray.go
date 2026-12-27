package wm

// Tray pill ids. The desktop fills these; the bar only draws them.
const (
	PillCPU       = "cpu"
	PillMemory    = "mem"
	PillWiFi      = "wifi"
	PillNetwork   = "net"
	PillTailscale = "tailscale"
	PillBluetooth = "bt"
	PillBattery   = "battery"
	PillVolume    = "volume"
	PillMedia     = "media"
	PillQuiet     = "quiet"
	PillClock     = "clock" // the bar clock, not a pill: its menu is Detail[PillClock]
)

// Pill is one item on the right of the bar. An empty Label is left out,
// so a machine without that device draws no pill for it.
type Pill struct {
	ID    string
	Label string
	Alert bool
}

// BarStatus is one sample of the tray. Detail holds the overlay lines for
// a pill, in the order a click shows them (a tab splits a line into two
// columns). The clock is not in here.
type BarStatus struct {
	Pills  []Pill
	Detail map[string][]string
}

// fitText shortens s with an ellipsis so width(s) <= maxW.
func fitText(s string, maxW int, width func(string) int) string {
	if s == "" || maxW <= 0 || width == nil {
		return ""
	}
	if width(s) <= maxW {
		return s
	}
	ell := "..."
	if width(ell) > maxW {
		return ""
	}
	rs := []rune(s)
	lo, hi, best := 0, len(rs), 0
	for lo <= hi {
		mid := (lo + hi) / 2
		if width(string(rs[:mid])+ell) <= maxW {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best == 0 {
		return ""
	}
	return string(rs[:best]) + ell
}
