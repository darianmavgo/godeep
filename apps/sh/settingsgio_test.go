package sh

import (
	"bytes"
	"context"
	"image"
	"net/netip"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/unit"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/wm"
	"godeep/net/bluetooth"
	"godeep/net/tailscale"
	"godeep/pkg/gooutside"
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

func TestSettingsInputPanes(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	s := sysState{keys: keyboardPref{Layouts: []string{"us", "german"}, Delay: 400, Rate: 30, Caps: "ctrl"}, ptr: defPointer, clock: clockPref{Zone: "Europe/Berlin", Format: "Mon 15:04"}, now: now}
	d, a := settingsDriver(t, env, "keyboard", s)
	d.shot("settings-keyboard")
	d.app.(*settingsApp).pane++
	d.frame()
	d.shot("settings-trackpad")
	a.pane++
	d.frame()
	a.edit("clock-zone", "").SetText("new")
	d.frame()
	d.shot("settings-clock")

	// The controls store what they show.
	setPref(a, "pointer", defPointer, func(p *pointerPref) { p.Tap = true })
	d.frame()
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, p := inputPrefs(ctx, st); !p.Tap || p.Natural {
		t.Errorf("stored %+v", p)
	}
	setPref(a, "pointer", defPointer, func(p *pointerPref) { p.Speed = 9000 })
	d.frame()
	if _, p := inputPrefs(ctx, st); p.Speed != 100 || !a.bad {
		t.Errorf("stored %+v, said %q", p, a.note)
	}
}

func TestClockSettings(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	defer deskClock.Store(nil)
	for in, want := range map[string]string{"europe/berlin": "Europe/Berlin", "Tokyo": "Asia/Tokyo", "America/New York": "America/New_York", "Asia/Pyongyang": "Asia/Pyongyang"} {
		if err := setClock(ctx, env, "zone", in); err != nil {
			t.Errorf("%s: %v", in, err)
		}
		if got := deskClock.Load().Zone; got != want {
			t.Errorf("%s is %s, want %s", in, got, want)
		}
	}
	if err := setClock(ctx, env, "zone", "Atlantis"); err == nil {
		t.Error("Atlantis is a time zone")
	}
	if err := setClock(ctx, env, "zone", "America/New_York"); err != nil {
		t.Fatal(err)
	}
	for month, want := range map[time.Month]string{time.January: "12:00 EST", time.July: "13:00 EDT"} {
		if got := time.Date(2026, month, 5, 17, 0, 0, 0, time.UTC).In(deskZone()).Format("15:04 MST"); got != want {
			t.Errorf("%s: %s, want %s", month, got, want)
		}
	}
	for _, z := range zones {
		if _, err := time.LoadLocation(z); err != nil {
			t.Errorf("offered zone %s: %v", z, err)
		}
	}
}

func TestKeyboardChange(t *testing.T) {
	for args, want := range map[string]string{
		"german us": "", "caps ctrl": "", "repeat 200 20": "", "repeat off": "",
		"klingon": "no layout", "caps shift": "Caps Lock can be", "repeat fast 1": "usage", "repeat 50 20": "100 to 3000",
	} {
		k := defKeyboard
		err := keyboardChange(strings.Fields(args))(&k)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("kbd %s: %v, want %q", args, err, want)
		}
	}
	k := keyboardPref{Layouts: []string{"us", "german", "french"}}
	k.next()
	if strings.Join(k.Layouts, " ") != "german french us" {
		t.Errorf("next gives %v", k.Layouts)
	}
}

func TestSettingsFrame1Populated(t *testing.T) {
	// Without Window()/poll() or manual live seeding, newSettingsApp must
	// synchronously populate fast local state before Frame 1.
	a := newSettingsApp(Env{}, "clock", "")(gioTheme(deskTheme(t), nil, nil), func() {}).(*settingsApp)
	if a.s.now.IsZero() || a.s.now.Year() < 2020 {
		t.Fatalf("Frame 1 wall time is empty/zero: %v", a.s.now)
	}
	if a.live.Load() == nil {
		t.Fatal("a.live is nil before Frame 1")
	}
	if a.s.disp != defDisplays {
		t.Errorf("Frame 1 displays = %+v, want %+v", a.s.disp, defDisplays)
	}
	if a.s.play.Volume != session.snap().Volume || a.s.play.Volume <= 0 {
		t.Errorf("Frame 1 volume = %d, want %d (>0)", a.s.play.Volume, session.snap().Volume)
	}
	if a.s.keys.Delay != defKeyboard.Delay || a.s.ptr != defPointer || a.s.energy != defEnergy || a.s.mic != defMic {
		t.Errorf("Frame 1 defaults missing: keys=%+v ptr=%+v energy=%+v mic=%+v", a.s.keys, a.s.ptr, a.s.energy, a.s.mic)
	}
	if a.th.TextSize != unit.Sp(wm.BaseFontSize) {
		t.Errorf("Settings theme TextSize = %v, want %v", a.th.TextSize, unit.Sp(wm.BaseFontSize))
	}
	d := &appDriver{t: t, app: a, size: image.Pt(920, 640)}
	for _, pane := range []string{"clock", "sound", "displays", "keyboard"} {
		for i, p := range settingsPanes {
			if p.id == pane {
				a.pane = i
			}
		}
		d.frame()
		if a.s.now.IsZero() || a.s.disp.Text == 0 {
			t.Errorf("pane %s cleared fast state on Frame 1: now=%v disp=%+v", pane, a.s.now, a.s.disp)
		}
	}

	// Stored godeep.db prefs must also be populated synchronously on Frame 1.
	ctx, env, _, _ := filesEnv(t)
	if _, err := changePref(ctx, env, "displays", defDisplays, func(p *displaysPref) error {
		p.Scale, p.Text = 2, 125
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := changePref(ctx, env, "mic", defMic, func(p *micPref) error {
		p.Level = 150
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a2 := newSettingsApp(env, "displays", "")(gioTheme(deskTheme(t), nil, nil), func() {}).(*settingsApp)
	if a2.s.disp.Scale != 2 || a2.s.disp.Text != 125 {
		t.Errorf("Frame 1 stored displays = %+v, want Scale=2 Text=125", a2.s.disp)
	}
	if a2.s.mic.Level != 150 {
		t.Errorf("Frame 1 stored mic = %+v, want Level=150", a2.s.mic)
	}
	if a2.s.now.IsZero() {
		t.Error("Frame 1 wall time zero with DB env")
	}
}

func TestSettingsMergedOverviewAndAbout(t *testing.T) {
	a := newSettingsApp(Env{}, "", "")(gioTheme(deskTheme(t), nil, nil), func() {}).(*settingsApp)
	if settingsPanes[a.pane].id != "overview" {
		t.Fatalf("default pane = %q, want overview", settingsPanes[a.pane].id)
	}
	if settingsPanes[1].id != "wi-fi" || settingsPanes[2].id != "bluetooth" || settingsPanes[3].id != "sound" {
		t.Fatalf("top fold panes = %q, %q, %q; want wi-fi, bluetooth, sound",
			settingsPanes[1].id, settingsPanes[2].id, settingsPanes[3].id)
	}
	a.about.read()
	d := &appDriver{t: t, app: a, size: image.Pt(1440, 900)}
	d.frame()
	d.shot("settings-overview-topfold")

	// Opening with about:<group> jumps straight into the embedded About System hardware view.
	aHW := newSettingsApp(Env{}, "about:"+groupTree, "")(gioTheme(deskTheme(t), nil, nil), func() {}).(*settingsApp)
	if aHW.hwGroup != hwGroupIndex(groupTree) {
		t.Fatalf("about:tree hwGroup = %d, want %d", aHW.hwGroup, hwGroupIndex(groupTree))
	}
	aHW.about.read()
	d2 := &appDriver{t: t, app: aHW, size: image.Pt(1440, 900)}
	d2.frame()
}

func TestTSAndNetMenus(t *testing.T) {
	lines, acts := tsMenu(tsFacts{})
	if len(lines) != len(acts) || !strings.Contains(strings.Join(acts, "|"), "ts-up") || !strings.Contains(strings.Join(acts, "|"), "settings:tailscale") {
		t.Fatalf("off tsMenu: lines=%q acts=%q", lines, acts)
	}
	lines, acts = tsMenu(tsFacts{AuthURL: "https://login.tailscale.com/a/123"})
	if !strings.Contains(strings.Join(acts, "|"), "auth:https://login.tailscale.com/a/123") || !strings.Contains(strings.Join(acts, "|"), "copy:https://login.tailscale.com/a/123") {
		t.Fatalf("auth tsMenu: lines=%q acts=%q", lines, acts)
	}
	lines, acts = tsMenu(tsFacts{
		Running:  true,
		Tailnet:  "example.ts.net",
		SelfName: "godeep-mac",
		SelfIP:   "100.64.0.5",
		SelfDNS:  "godeep-mac.example.ts.net.",
		Peers: []tailscale.Peer{
			{HostName: "offline-box", Online: false, OS: "linux"},
			{HostName: "darianpc", Online: true, OS: "windows", IPs: []netip.Addr{netip.MustParseAddr("100.64.0.9")}},
		},
	})
	joined := strings.Join(acts, "|")
	for _, want := range []string{"ts-down", "ts-refresh", "copy:100.64.0.5", "copy:100.64.0.9", "settings:network"} {
		if !strings.Contains(joined, want) {
			t.Errorf("running tsMenu missing %q in %q", want, joined)
		}
	}

	nLines, nActs := netMenu(netFacts{
		Name:     "Home",
		Up:       true,
		Addr:     "192.168.1.50/24",
		IP:       "192.168.1.50",
		Router:   "192.168.1.1",
		DNS:      "1.1.1.1",
		Source:   "dhcp",
		CanRenew: true,
		LANPeers: []gooutside.PeerRecord{{ID: "p1", Name: "Win11", Addr: "192.168.1.22", OS: "windows", Online: true}},
	})
	if len(nLines) != len(nActs) {
		t.Fatalf("netMenu len mismatch: %d vs %d", len(nLines), len(nActs))
	}
	nj := strings.Join(nActs, "|")
	for _, want := range []string{"copy:192.168.1.50", "copy:192.168.1.1", "copy:192.168.1.22", "net-renew", "net-scan", "settings:network", "settings:tailscale"} {
		if !strings.Contains(nj, want) {
			t.Errorf("netMenu missing %q in %q", want, nj)
		}
	}
}

func TestSettingsTailscaleAndNetworkPanes(t *testing.T) {
	ctx := context.Background()
	_, env, _, _ := filesEnv(t)
	env.Tailscale = tailscale.NewService(env.FS, nil)

	// Save and read back tailscale_config via putTailscaleConfig / loadTailscaleConfig.
	want := tailscaleSavedConfig{Hostname: "godeep-test", Tailnet: "example.ts.net", Auto: "false"}
	if err := putTailscaleConfig(ctx, env, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadTailscaleConfig(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hostname != want.Hostname || got.Tailnet != want.Tailnet || got.Auto != want.Auto {
		t.Fatalf("saved config = %+v, want %+v", got, want)
	}

	// TS_AUTHKEY secret acts as fallback when tailscale.config.auth_key is unset.
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutSecret(ctx, "TS_AUTHKEY", "tskey-auth-from-secret", "test"); err != nil {
		t.Fatal(err)
	}
	got, err = loadTailscaleConfig(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthKey != "tskey-auth-from-secret" {
		t.Fatalf("AuthKey fallback = %q, want tskey-auth-from-secret", got.AuthKey)
	}
	// Explicit tailscale.config.auth_key overrides the secret fallback.
	withKey := want
	withKey.AuthKey = "tskey-auth-explicit"
	if err := putTailscaleConfig(ctx, env, withKey); err != nil {
		t.Fatal(err)
	}
	got, err = loadTailscaleConfig(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthKey != "tskey-auth-explicit" {
		t.Fatalf("explicit AuthKey = %q, want tskey-auth-explicit", got.AuthKey)
	}

	// Render Tailscale pane: off, auth-URL, running with peers.
	for name, state := range map[string]tailscale.ServiceState{
		"off":     {},
		"authurl": {Starting: true, AuthURL: "https://login.tailscale.com/a/test"},
		"running": {
			Running: true,
			Status: tailscale.Status{
				BackendState: "Running",
				TailnetName:  "example.ts.net",
				Self:         tailscale.Peer{HostName: "godeep-mac", DNSName: "godeep-mac.example.ts.net.", IPs: []netip.Addr{netip.MustParseAddr("100.64.0.5")}},
				Peers:        []tailscale.Peer{{HostName: "darianpc", Online: true, SameUser: true, OS: "windows", IPs: []netip.Addr{netip.MustParseAddr("100.64.0.9")}}},
			},
		},
	} {
		d, a := settingsDriver(t, env, "tailscale", sysState{
			tsAvail: true,
			tsState: state,
			tsSaved: want,
		})
		if settingsPanes[a.pane].id != "tailscale" {
			t.Fatalf("%s: wrong pane %q", name, settingsPanes[a.pane].id)
		}
		d.frame()
	}

	// Render Network pane with local interfaces + LAN peers + tailscale link.
	d, _ := settingsDriver(t, env, "network", sysState{
		network:  "Home",
		addr:     "192.168.1.50/24",
		localIP:  "192.168.1.50",
		router:   "192.168.1.1",
		dns:      "1.1.1.1",
		source:   "dhcp",
		canRenew: true,
		ifaces:   []localIface{{Name: "eth0", Kind: "ethernet", State: "up", Addr: "192.168.1.50/24", MAC: "00:11:22:33:44:55"}},
		lanPeers: []gooutside.PeerRecord{{ID: "p1", Name: "Win11", Addr: "192.168.1.22", Port: 5644, OS: "windows", Trusted: true, Online: true}},
		tsAvail:  true,
	})
	d.frame()

	// Exercise network & tailscale CLI builtins.
	var out bytes.Buffer
	cliEnv := env
	cliEnv.Out = &out
	if err := networkCmd(ctx, cliEnv, nil, []string{"status"}); err != nil {
		t.Fatalf("network status: %v", err)
	}
	if !strings.Contains(out.String(), "Local Network:") || !strings.Contains(out.String(), "Tailscale:") {
		t.Fatalf("network status output:\n%s", out.String())
	}
	out.Reset()
	if err := networkCmd(ctx, cliEnv, nil, []string{"peers"}); err != nil {
		t.Fatalf("network peers: %v", err)
	}
	out.Reset()
	if err := tailscaleCmd(ctx, cliEnv, nil, nil); err != nil {
		t.Fatalf("tailscale (no args): %v", err)
	}
	if !strings.Contains(out.String(), "tailscale: stopped") {
		t.Fatalf("tailscale summary output:\n%s", out.String())
	}
	out.Reset()
	if err := tailscaleCmd(ctx, cliEnv, nil, []string{"auto", "on"}); err != nil {
		t.Fatalf("tailscale auto on: %v", err)
	}
	if got, _ = loadTailscaleConfig(ctx, env); got.Auto != "true" {
		t.Fatalf("after auto on, Auto = %q, want true", got.Auto)
	}
	if err := tailscaleCmd(ctx, cliEnv, nil, []string{"auto", "off"}); err != nil {
		t.Fatalf("tailscale auto off: %v", err)
	}
	if got, _ = loadTailscaleConfig(ctx, env); got.Auto != "false" {
		t.Fatalf("after auto off, Auto = %q, want false", got.Auto)
	}
}
