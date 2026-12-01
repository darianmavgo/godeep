package bootpolicy

import "testing"

func TestAppleM1NetSSH(t *testing.T) {
	keep := []string{
		"godeep,fbcon",
		"godeep,wfe-idle",
		"godeep,applem1-features",
		"apple,t6000-wdt",
		"apple,spi-hid-transport",
		"apple,t6000-i2c",
		"apple,t6000-dwc3",
		"apple,t6000-smc",
		"godeep,smc-rtc",
		"apple,t6000-spmi",
		"arm,pl011",
	}
	drop := []string{
		"apple,agx-t6000",
		"apple,t6000-dcp",
		"apple,t6000-pcie",
		"apple,t6000-acio",
		"apple,t6000-isp",
		"apple,t6000-ane",
		"apple,t6000-nvme-ans2",
		"apple,t6000-sio",
		"apple,t6000-admac",
		"apple,t6000-mca",
		"apple,t6000-avd",
		"apple,t6000-fpwm",
		"apple,s5l-uart",
		"apple,cd321x",
		"ti,tmp103",
		"parade,DP855",
		"ti,tas2764",
		"pciclass,028000",
	}
	for _, c := range keep {
		if !AppleM1NetSSH(c) {
			t.Errorf("AppleM1NetSSH(%q) = false, want true", c)
		}
	}
	for _, c := range drop {
		if AppleM1NetSSH(c) {
			t.Errorf("AppleM1NetSSH(%q) = true, want false", c)
		}
	}
}
