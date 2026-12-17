package sh

import (
	"context"
	"image"
	"strings"
	"testing"

	"gioui.org/io/key"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/net/bluetooth"
)

func someNets() []brcmfmac.BSS {
	return []brcmfmac.BSS{
		{SSID: "Cafe", RSSI: -70, Channel: 6, Band: 2, Security: brcmfmac.Open},
		{SSID: "Home", RSSI: -60, Channel: 1, Band: 2, Security: brcmfmac.WPA2PSK},
		{SSID: "Home", RSSI: -48, Channel: 149, Band: 5, Security: brcmfmac.WPA2WPA3},
		{SSID: "Office", RSSI: -40, Channel: 36, Band: 5, Security: brcmfmac.Enterprise},
		{SSID: "Neighbor", RSSI: -81, Channel: 11, Band: 2, Security: brcmfmac.WPA2PSK},
		{SSID: "", RSSI: -30},
	}
}

func TestWifiNets(t *testing.T) {
	saved := []brcmfmac.Network{{SSID: "Home", Passphrase: "x"}, {SSID: "Cabin", Passphrase: "x"}, {SSID: "Cafe"}}
	var got []string
	for _, n := range wifiNets(someNets(), saved, brcmfmac.WiFiSnap{Associated: true, SSID: "Cafe"}) {
		got = append(got, n.SSID)
		if n.SSID == "Home" && (n.RSSI != -48 || n.Band != 5 || !n.Saved) {
			t.Errorf("Home is %+v, want its strongest access point", n)
		}
	}
	if s := strings.Join(got, " "); s != "Cafe Home Office Neighbor Cabin" {
		t.Errorf("order %s", s)
	}
}

func TestWifiMenu(t *testing.T) {
	st := wifiState{seen: someNets(), saved: []brcmfmac.Network{{SSID: "Home", Passphrase: "x"}}}
	lines, acts := wifiMenu(brcmfmac.WiFiSnap{Booted: true, Associated: true, SSID: "Home"}, st)
	if len(lines) != len(acts) {
		t.Fatalf("%d lines, %d actions", len(lines), len(acts))
	}
	all := strings.Join(acts, "|")
	for _, want := range []string{"leave", "join:Cafe", "ask:Neighbor", "scan", "off", "settings"} {
		if !strings.Contains("|"+all+"|", "|"+want+"|") {
			t.Errorf("no action %q in %q", want, all)
		}
	}
	if strings.Contains(all, "Office") {
		t.Error("an enterprise network can be clicked, but can't be joined")
	}
	if _, acts := wifiMenu(brcmfmac.WiFiSnap{Booted: true, Off: true}, st); strings.Join(acts, "|") != "|on|settings" {
		t.Errorf("menu while off: %q", acts)
	}
}

func TestBTMenu(t *testing.T) {
	lines, acts := btMenu(btFacts{State: "ready", Devs: []bluetooth.DeviceSnap{
		{Addr: "aa", Name: "Mouse", Connected: true, Battery: 80}, {Addr: "bb", Name: "Buds", Battery: -1}}})
	if acts[0] != "disconnect:aa" || acts[1] != "connect:bb" || !strings.Contains(lines[0], "80%") {
		t.Errorf("%q %q", lines, acts)
	}
}

func TestNetPref(t *testing.T) {
	for _, c := range []struct {
		n    netPref
		want string // of the error; "": none
	}{
		{netPref{Mode: "auto"}, ""},
		{netPref{Mode: "auto", DNS: []string{"1.1.1.1", "9.9.9.9"}}, ""},
		{netPref{Mode: "auto", DNS: []string{"one"}}, "DNS"},
		{netPref{Mode: "manual", Address: "192.168.1.20", Router: "192.168.1.1"}, ""},
		{netPref{Mode: "manual", Address: "192.168.1.300"}, "isn't an address"},
		{netPref{Mode: "manual", Address: "192.168.1.20/24", Router: "x"}, "router"},
	} {
		_, err := c.n.setup()
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.n, err, c.want)
		}
	}
	s, _ := netPref{Mode: "manual", Address: "10.0.0.5"}.setup()
	if s.Addr.Bits() != 24 {
		t.Errorf("an address without a size is %v", s.Addr)
	}
}

// settingsDriver shows a pane of the window with s as the system's state.
func settingsDriver(t *testing.T, env Env, pane string, s sysState) (*appDriver, *settingsApp) {
	a := newSettingsApp(env, pane, "")(gioTheme(deskTheme(t), nil, nil), func() {}).(*settingsApp)
	a.wifi.scanned = true
	a.live.Store(&s)
	d := &appDriver{t: t, app: a, size: image.Pt(920, 640)}
	d.frame()
	return d, a
}

func TestSettingsWiFiPane(t *testing.T) {
	d, a := settingsDriver(t, Env{}, "wi-fi", sysState{
		wifi:  &brcmfmac.WiFiSnap{Booted: true, Associated: true, SSID: "Home"},
		saved: []brcmfmac.Network{{SSID: "Home", Passphrase: "x"}, {SSID: "Cabin", Passphrase: "x"}}, addr: "192.168.1.7/24"})
	a.wifi.seen = someNets()
	d.frame()
	d.shot("settings-wifi")
	a.wifi.ask, a.wifi.focus = "Neighbor", true
	d.frame()
	d.typed("secret12")
	if got := a.typed("wifi-pass"); got != "secret12" {
		t.Errorf("typed password %q", got)
	}
	d.shot("settings-wifi-password")
	d.key(key.NameEscape, 0)
	if a.wifi.ask != "" {
		t.Error("Esc didn't close the password field")
	}
}

func TestSettingsNetworkPane(t *testing.T) {
	ctx := context.Background()
	_, env, _, _ := filesEnv(t)
	d, a := settingsDriver(t, env, "network", sysState{network: "Home", net: netPref{Mode: "manual", Address: "192.168.1.20/24", Router: "192.168.1.1", DNS: []string{"1.1.1.1"}},
		addr: "192.168.1.20/24", router: "192.168.1.1", dns: "1.1.1.1", source: "manual"})
	d.shot("settings-network")
	if a.typed("net-addr") != "192.168.1.20/24" || a.typed("net-dns") != "1.1.1.1" {
		t.Errorf("fields show %q %q", a.typed("net-addr"), a.typed("net-dns"))
	}
	n := netPref{Mode: "auto", DNS: []string{"9.9.9.9"}}
	if err := saveNet(ctx, env, "Home", n); err != nil {
		t.Fatal(err)
	}
	if got, err := netPrefFor(ctx, env, "Home"); err != nil || got.String() != n.String() {
		t.Errorf("saved %v, read %v, %v", n, got, err)
	}
	if err := saveNet(ctx, env, "Home", netPref{Mode: "auto"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := netPrefFor(ctx, env, "Home"); len(got.DNS) != 0 {
		t.Errorf("still %v after automatic", got)
	}
}

func TestSettingsBluetoothPane(t *testing.T) {
	d, a := settingsDriver(t, Env{}, "bluetooth", sysState{})
	b := a.bt
	b.host = &bluetooth.Host{}
	b.bonds = []bluetooth.Bond{{Addr: "D9:DB:FC:07:93:16", Name: "MX Master 3S"}, {Addr: "AA:BB:CC:DD:EE:03", Name: "Keychron K2"}}
	b.snap = bluetooth.HostSnap{State: "ready", Conns: []bluetooth.ConnSnap{{Addr: "D9:DB:FC:07:93:16", Name: "MX Master 3S", Battery: 80}}}
	d.frame()
	d.shot("settings-bluetooth")
	if !b.power.Value {
		t.Error("the switch shows off")
	}
	b.snap.Off = true
	d.frame()
	d.shot("settings-bluetooth-off")
	if b.power.Value {
		t.Error("the switch shows on")
	}
}
