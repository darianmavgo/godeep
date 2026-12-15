package netbringup

import (
	"fmt"
	"strings"

	"godeep/assets/dtb"
	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/pkg/goboot/bootargs"
	"godeep/pkg/goboot/kboot"
)

// TreeInfo is what Inspect finds on a prepared FDT for Wi-Fi bring-up.
type TreeInfo struct {
	OK         bool
	Notes      []string
	HasPCIe    bool
	HasAPCIE   bool // apple,apcie-phy present (GoBoot must program the RC)
	HasSMC     bool
	HasWifi    bool
	HasWifiMAC bool
	HasWifiCal bool
	Antenna    string
}

// PrepareInput is enough of the platform to run kboot.Prepare for net.
type PrepareInput struct {
	ADT      *adt.Node
	BootArgs *bootargs.Args
	Compat   string // e.g. "apple,j316s"; empty → from ADT target-type
	BaseDTB  []byte // optional override; empty → assets/dtb.ForCompat
}

// PrepareTree builds the net-capable FDT: builtin (or BaseDTB) + ADT facts
// (Wi-Fi MAC/cal/antenna, APCIE tunables). Same path kboot uses before a
// kernel hand-off; here GoBoot keeps the tree in memory for drivers.
func PrepareTree(in PrepareInput) (*fdt.Node, *kboot.Result, error) {
	if in.ADT == nil {
		return nil, nil, fmt.Errorf("netbringup: no ADT")
	}
	raw := in.BaseDTB
	if len(raw) == 0 {
		compat := in.Compat
		if compat == "" {
			compat = appleCompat(in.ADT)
		}
		var ok bool
		raw, ok = dtb.ForCompat(compat)
		if !ok {
			return nil, nil, fmt.Errorf("netbringup: no built-in DTB for %q", compat)
		}
	}
	f := &kboot.Facts{Release: map[uint64]uint64{}}
	if in.BootArgs != nil {
		f.PhysBase = in.BootArgs.PhysBase
		f.MemSize = in.BootArgs.MemSize
		f.VirtBase = in.BootArgs.VirtBase
		v := in.BootArgs.Video
		f.Video.Base, f.Video.Stride = v.Base, v.Stride
		f.Video.Width, f.Video.Height, f.Video.Depth = v.Width, v.Height, v.Depth
	}
	if f.PhysBase == 0 {
		// Host tests and incomplete boot_args: enough for setMemory to keep a region.
		f.PhysBase = 0x10000000000
		f.MemSize = 0x7_f000_0000
	}
	f.FromADT(in.ADT)
	f.Version = "goboot-netbringup"
	r, err := kboot.Prepare(raw, f)
	if err != nil {
		return nil, nil, err
	}
	root, err := fdt.Parse(r.DTB)
	if err != nil {
		return nil, r, err
	}
	return root, r, nil
}

// InspectTree records whether the prepared FDT has the Wi-Fi path nodes.
func InspectTree(root *fdt.Node, notes []string) *TreeInfo {
	info := &TreeInfo{Notes: append([]string(nil), notes...)}
	if root == nil {
		return info
	}
	root.Walk(func(n *fdt.Node) {
		if n.Compatible("apple,t6000-pcie") {
			info.HasPCIe = true
			if _, ok := n.Props["apple,apcie-phy"]; ok {
				info.HasAPCIE = true
			}
		}
		if n.Compatible("apple,t6000-smc") {
			info.HasSMC = true
		}
	})
	if w := alias(root, "wifi0"); w != nil {
		info.HasWifi = true
		if mac := w.Props["local-mac-address"]; len(mac) == 6 {
			info.HasWifiMAC = true
		}
		if cal := w.Props["brcm,cal-blob"]; len(cal) > 0 {
			info.HasWifiCal = true
		}
		if a := w.Props["apple,antenna-sku"]; len(a) > 0 {
			info.Antenna = strings.TrimRight(string(a), "\x00")
		}
	}
	info.OK = info.HasPCIe && info.HasSMC && info.HasWifi
	return info
}

func appleCompat(root *adt.Node) string {
	t, _ := root.Prop("target-type")
	s := strings.TrimRight(string(t), "\x00")
	if s == "" {
		return "apple,j316s"
	}
	return "apple," + strings.ToLower(s)
}

func alias(root *fdt.Node, name string) *fdt.Node {
	a := root.Find("/aliases")
	if a == nil {
		return nil
	}
	p := strings.TrimRight(string(a.Props[name]), "\x00")
	if p == "" {
		return nil
	}
	return root.Find(p)
}
