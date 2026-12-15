package netbringup

import (
	"encoding/binary"
	"strings"
	"testing"

	"godeep/assets/dtb"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/smc"
	"godeep/kernel/adt"
)

func TestParseConf(t *testing.T) {
	c, err := ParseConf([]byte("# hi\nssid=home\npassphrase=secret12\ntransport=lan\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.SSID != "home" || c.Passphrase != "secret12" || c.Transport != TransportLAN {
		t.Fatalf("%+v", c)
	}
	if _, err := ParseConf([]byte("ssid=x\npassphrase=short\n")); err == nil {
		t.Fatal("short passphrase accepted")
	}
	if _, err := ParseConf([]byte("ssid=home\ntransport=wireguard\n")); err == nil {
		t.Fatal("bad transport accepted")
	}
	out := FormatConf(c)
	if !strings.Contains(out, "ssid=home") || !strings.Contains(out, "passphrase=secret12") {
		t.Fatal(out)
	}
}

func TestParseNetworksJSON(t *testing.T) {
	c, err := ParseNetworksJSON([]byte(`{"networks":[{"ssid":"cafe","passphrase":"coffeebar"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.SSID != "cafe" || c.Passphrase != "coffeebar" {
		t.Fatalf("%+v", c)
	}
}

func TestCheckFirmware(t *testing.T) {
	info := CheckFirmware()
	_ = info.String()
	if info.OK && (info.Image == 0 || info.NVRAM == 0) {
		t.Fatalf("OK with empty blobs: %+v", info)
	}
}

func TestAssessBlockers(t *testing.T) {
	p := Assess(Config{}, "", FirmwareInfo{}, nil)
	if p.Ready() {
		t.Fatal("empty plan ready")
	}
	var sawCred, sawFW bool
	for _, b := range p.Blockers {
		if b.Stage == StageCredentials && b.Decide {
			sawCred = true
		}
		if b.Stage == StageFirmware && b.Decide {
			sawFW = true
		}
	}
	if !sawCred || !sawFW {
		t.Fatalf("missing decide blockers: %s", p.Summary())
	}
	p2 := Assess(Config{SSID: "home", Passphrase: "secret12", Transport: TransportLAN}, "wifi.conf",
		FirmwareInfo{OK: true, Image: 1, NVRAM: 1},
		&TreeInfo{OK: true, HasPCIe: true, HasSMC: true, HasWifi: true, HasAPCIE: true})
	if !p2.Ready() {
		t.Fatal(p2.Summary())
	}
	p3 := Assess(Config{SSID: "home", Passphrase: "secret12", Transport: TransportTailscale}, "wifi.conf",
		FirmwareInfo{OK: true, Image: 1, NVRAM: 1},
		&TreeInfo{OK: true, HasPCIe: true, HasSMC: true, HasWifi: true, HasAPCIE: true})
	found := false
	for _, b := range p3.Blockers {
		if b.Stage == StageTailscale && b.Decide {
			found = true
		}
	}
	if !found {
		t.Fatal("tailscale decide missing")
	}
}

func cs(s string) []byte { return append([]byte(s), 0) }

func leU32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func adtAddr(addr, size uint64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b[0:], uint32(addr))
	binary.LittleEndian.PutUint32(b[4:], uint32(addr>>32))
	binary.LittleEndian.PutUint32(b[8:], uint32(size))
	binary.LittleEndian.PutUint32(b[12:], uint32(size>>32))
	return b
}

func TestPrepareTreeAndDevices(t *testing.T) {
	if len(dtb.J316s) == 0 {
		t.Skip("no builtin DTB")
	}
	reg := append(adtAddr(0, 0), adtAddr(0, 0)...)
	reg = append(reg, adtAddr(0x5_8008_0000, 0x90000)...)
	reg = append(reg, adtAddr(0x5_800c_0000, 0x20000)...)
	reg = append(reg, adtAddr(0x5_8c00_0000, 0x4000)...)
	reg = append(reg, adtAddr(0x2_3d2b_c000, 0x1000)...)
	local := make([]byte, 24)
	binary.LittleEndian.PutUint32(local[0:], 0x10)
	binary.LittleEndian.PutUint32(local[4:], 4)
	binary.LittleEndian.PutUint64(local[8:], 0xff)
	binary.LittleEndian.PutUint64(local[16:], 1)
	sku := make([]byte, 16)
	copy(sku[8:], "X0\x00")

	root := &adt.Node{Props: []adt.Prop{
		{Name: "name", Value: cs("device-tree")},
		{Name: "target-type", Value: cs("J316s")},
		{Name: "compatible", Value: append(cs("J316sAP"), cs("MacBookPro18,1")...)},
	}, Children: []*adt.Node{
		{Props: []adt.Prop{
			{Name: "name", Value: cs("chosen")},
			{Name: "mac-address-wifi0", Value: []byte{1, 2, 3, 4, 5, 6}},
			{Name: "random-seed", Value: make([]byte, 64)},
		}},
		{Props: []adt.Prop{
			{Name: "name", Value: cs("arm-io")},
			{Name: "#address-cells", Value: leU32(2)},
			{Name: "#size-cells", Value: leU32(2)},
		}, Children: []*adt.Node{
			{Props: []adt.Prop{
				{Name: "name", Value: cs("apcie")},
				{Name: "compatible", Value: cs("apcie,t6000")},
				{Name: "reg", Value: reg},
				{Name: "apcie-phy-ip-pll-tunables", Value: local},
				{Name: "apcie-phy-ip-auspma-tunables", Value: local},
			}, Children: []*adt.Node{
				{Props: []adt.Prop{{Name: "name", Value: cs("pci-bridge0")}}, Children: []*adt.Node{
					{Props: []adt.Prop{
						{Name: "name", Value: cs("wlan")},
						{Name: "wifi-antenna-sku-info", Value: sku},
						{Name: "wifi-calibration-msf", Value: []byte("WIFICAL")},
					}},
				}},
			}},
		}},
	}}
	tree, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	fdtRoot, res, err := PrepareTree(PrepareInput{ADT: tree, Compat: "apple,j316s", BaseDTB: dtb.J316s})
	if err != nil {
		t.Fatal(err)
	}
	info := InspectTree(fdtRoot, res.Notes)
	if !info.OK || !info.HasPCIe || !info.HasSMC || !info.HasWifi {
		t.Fatalf("inspect: %+v", info)
	}
	if !info.HasAPCIE {
		t.Fatal("expected apple,apcie-phy from ADT")
	}
	if !info.HasWifiMAC {
		t.Fatal("expected wifi MAC")
	}
	if info.Antenna != "X0" {
		t.Fatalf("antenna %q", info.Antenna)
	}
	if cal := WifiCalBlob(fdtRoot); string(cal) != "WIFICAL" {
		t.Fatalf("cal %q", cal)
	}
	nodes, err := DeviceNodes(fdtRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Name != "smc" || nodes[1].Name != "pcie0" {
		t.Fatalf("%+v", nodes)
	}
	if _, ok := nodes[0].Config.(smc.Config); !ok {
		t.Fatalf("smc config %T", nodes[0].Config)
	}
	pc, ok := nodes[1].Config.(pcie.Config)
	if !ok {
		t.Fatalf("pcie config %T", nodes[1].Config)
	}
	if pc.Bringup == nil || pc.Bringup.PHY == 0 {
		t.Fatalf("pcie bringup: %+v", pc.Bringup)
	}
	if len(nodes[1].Needs) == 0 || nodes[1].Needs[0] != pcie.SMCDevice {
		t.Fatalf("pcie needs: %v", nodes[1].Needs)
	}
	plan := Assess(Config{SSID: "home", Passphrase: "secret12", Transport: TransportLAN}, "test",
		CheckFirmware(), info)
	if !plan.TreeOK || !plan.HasAPCIE {
		t.Fatal(plan.Summary())
	}
}
