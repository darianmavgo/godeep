package kboot

import (
	"fmt"
	"strings"

	"godeep/kernel/adt"
	"godeep/pkg/goboot/adtx"
)

// FromADT fills the facts the ADT holds: firmware versions, serial number,
// notch, seeds, MAC addresses, Wi-Fi antenna and calibration, preboot UUID.
// m1n1 reports system-fw-version and os-fw-version as macOS versions from
// a table; GoBoot passes the iBoot strings for both.
func (f *Facts) FromADT(root *adt.Node) {
	f.Serial = adtx.Str(root, "serial-number")
	if p := root.Find("/product"); p != nil {
		if f.Serial == "" {
			f.Serial = adtx.Str(p, "serial-number")
		}
		v, _ := adtx.U32(p, "partially-occluded-display")
		f.Notch = v != 0
	}
	if c := root.Find("/chosen"); c != nil {
		f.IBoot2 = adtx.Str(c, "firmware-version")
		f.IBoot1 = adtx.Str(c, "system-firmware-version")
		f.SystemFW = LookupFirmware(f.IBoot1).Name
		f.OSFW = LookupFirmware(f.IBoot2).Name
		if s, ok := c.Prop("random-seed"); ok {
			f.RandomSeed = append([]byte(nil), s...)
		}
		f.MACs = map[string][6]byte{}
		for _, a := range []string{"bluetooth0", "ethernet0", "ethernet1", "wifi0"} {
			if v, ok := c.Prop("mac-address-" + a); ok && len(v) == 6 {
				f.MACs[a] = [6]byte(v)
			}
		}
		u, ok := c.Prop("apfs-preboot-uuid")
		if !ok {
			u, ok = c.Prop("boot-uuid")
		}
		switch {
		case ok && len(u) == 16:
			f.PrebootUUID = fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
		case ok && (len(u) == 36 || len(u) == 37):
			f.PrebootUUID = string(u[:36])
		}
	}
	carveout := root.Find("/chosen/carveout-memory-map")
	if carveout != nil {
		f.Carveouts = map[string]CarveoutRegion{}
		for _, prop := range carveout.Props {
			if strings.HasPrefix(prop.Name, "region-id-") && len(prop.Value) >= 16 {
				u := adtx.U64s(carveout, prop.Name)
				if len(u) >= 2 && u[0] != 0 && u[1] != 0 {
					f.Carveouts[prop.Name] = CarveoutRegion{Base: u[0], Size: u[1]}
				}
			}
		}
	}
	if vram := root.Find("/vram"); vram != nil {
		if base, size, err := adtx.Reg(vram, "reg", 0); err == nil && base != 0 && size != 0 {
			f.VRAM = CarveoutRegion{Base: base, Size: size}
		}
	}
	for _, name := range []string{"sio", "sio1"} {
		if sn := root.Find("/arm-io/" + name); sn != nil {
			segs := ParseSegments(sn, carveout)
			if len(segs) > 0 {
				f.SIO = append(f.SIO, SIOFacts{Alias: name, Segments: segs})
			}
		}
	}
	ispNode := root.Find("/arm-io/isp")
	if ispNode == nil {
		ispNode = root.Find("/arm-io/isp0")
	}
	if ispNode != nil {
		f.ISP.Segments = ParseSegments(ispNode, carveout)
	}
	if g, ok := ParseGPUFromADT(root); ok {
		f.GPU = g
	}
	if w := root.Find("/arm-io/wlan"); w != nil {
		if info, ok := w.Prop("wifi-antenna-sku-info"); ok && len(info) >= 16 {
			f.WifiAntenna = strings.TrimRight(string(info[8:16]), "\x00")
		}
		if cal, ok := w.Prop("wifi-calibration-msf"); ok {
			f.WifiCal = append([]byte(nil), cal...)
		}
	}
	if bt := root.Find("/arm-io/bluetooth"); bt != nil {
		if cal, ok := bt.Prop("bluetooth-taurus-calibration-bf"); ok && len(cal) > 0 {
			f.BTCalBF = append([]byte(nil), cal...)
		}
		if cal, ok := bt.Prop("bluetooth-taurus-calibration"); ok && len(cal) > 0 {
			f.BTCal = append([]byte(nil), cal...)
		}
	}
}
