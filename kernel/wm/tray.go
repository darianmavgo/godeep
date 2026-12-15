package wm

import "image"

// Tray pill ids. The desktop fills these; the bar only draws them.
const (
	PillCPU       = "cpu"
	PillMemory    = "mem"
	PillWiFi      = "wifi"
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
// columns). The clock and the Power pill are not in here.
type BarStatus struct {
	Pills  []Pill
	Detail map[string][]string
}

// pillHit is where a pill was drawn, for clicks.
type pillHit struct {
	ID    string
	Label string
	Alert bool
	Rect  image.Rectangle
}

// layoutPills places pills in slice order, right-aligned so the last pill
// sits against right. A pill that would pass minX, and everything to its
// left, is left out. textW is the width of a label in pixels.
func layoutPills(pills []Pill, right, y, height, gap, pad, minX int, textW func(string) int) []pillHit {
	if textW == nil || height <= 0 {
		return nil
	}
	var hits []pillHit
	x := right
	for i := len(pills) - 1; i >= 0; i-- {
		p := pills[i]
		if p.Label == "" {
			continue
		}
		w := textW(p.Label) + 2*pad
		if w < 2*pad {
			w = 2 * pad
		}
		nx := x - w
		if nx < minX {
			break
		}
		hits = append(hits, pillHit{
			ID: p.ID, Label: p.Label, Alert: p.Alert,
			Rect: image.Rect(nx, y, x, y+height),
		})
		x = nx - gap
	}
	for i, j := 0, len(hits)-1; i < j; i, j = i+1, j-1 {
		hits[i], hits[j] = hits[j], hits[i]
	}
	return hits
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
