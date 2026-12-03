package applem1

import (
	"testing"

	"godeep/drivers/apple/ans"
	"godeep/drivers/apple/cd321x"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/i2c"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/smc"
	"godeep/drivers/apple/spihid"
	"godeep/drivers/apple/wdt"
	"godeep/kernel/dev"
)

func TestSafeSplit(t *testing.T) {
	nodes := []dev.Node{
		{Name: "wdt", Compatible: wdt.Compatibles[0]},
		{Name: "nvme0", Compatible: ans.Compatible},
		{Name: "spi3", Compatible: spihid.Compatible},
		{Name: "i2c0", Compatible: i2c.Compatible},
		{Name: "smc", Compatible: smc.Compatible},
		{Name: "hpm0", Compatible: cd321x.Compatible},
		{Name: "usb0", Compatible: dwc3.Compatible},
		{Name: "pcie0", Compatible: pcie.Compatible},
		{Name: "rtc", Compatible: smc.RTCCompatible},
	}
	keep, off := safeSplit(nodes)
	var k, o []string
	for _, n := range keep {
		k = append(k, n.Name)
	}
	for _, n := range off {
		o = append(o, n.Name)
	}
	if got, want := k, []string{"wdt", "spi3", "i2c0", "smc", "hpm0", "usb0", "pcie0"}; !equal(got, want) {
		t.Errorf("keep = %v, want %v", got, want)
	}
	if got, want := o, []string{"nvme0", "rtc"}; !equal(got, want) {
		t.Errorf("off = %v, want %v", got, want)
	}
}

func TestSafeTurnsOnPCIe(t *testing.T) {
	for _, c := range []struct {
		args string
		held bool
	}{
		{"", false},                         // normal boot: on by default, as Linux
		{"godeep.safe", false},              // safe mode: on for Wi-Fi
		{"godeep.safe godeep.nopcie", true}, // no* wins
		{"godeep.pcie", false},
	} {
		if got := featureHeldSafe(c.args, "pcie", "godeep.pcie", true, true); got != c.held {
			t.Errorf("%q: held = %v, want %v", c.args, got, c.held)
		}
	}
	if !featureHeldSafe("godeep.safe", "agx", "godeep.agx", false, false) {
		t.Error("safe mode turned on agx")
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSafeListedOnlyDrivers(t *testing.T) {
	dev.Register(dev.Driver{Compatible: "test,safe-listed"})
	if !safeListed(dev.Node{Name: "x", Compatible: "test,safe-listed"}) {
		t.Error("a device with a driver is hidden")
	}
	if safeListed(dev.Node{Name: "power-controller@4010", Compatible: "apple,t6000-pmgr-pwrstate"}) {
		t.Error("a power domain is listed")
	}
	if got := safeHelp(dev.Node{Compatible: "apple,t6000-fpwm"}); got != "keyboard backlight (apple,t6000-fpwm)" {
		t.Errorf("help = %q", got)
	}
}
