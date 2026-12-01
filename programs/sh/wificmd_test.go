package sh

import (
	"context"
	"strings"
	"testing"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
)

type fakeRadio struct {
	joined string
}

func (f *fakeRadio) Scan(context.Context) ([]brcmfmac.BSS, error) {
	return []brcmfmac.BSS{{
		SSID: "GoDeep", BSSID: [6]byte{0x02, 0, 0, 0, 0, 1}, Channel: 36, RSSI: -40, WPA2: true,
	}}, nil
}
func (f *fakeRadio) Connect(_ context.Context, ssid, _ string) error {
	f.joined = ssid
	return nil
}
func (f *fakeRadio) Disconnect(context.Context) error { f.joined = ""; return nil }
func (f *fakeRadio) Devices() []string                { return []string{"up, not associated"} }

func TestWifiScanAndJoin(t *testing.T) {
	radio := &fakeRadio{}
	dev.Register(dev.Driver{Compatible: "test,wifi", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(radio)
		<-ctx.Done()
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := dev.NewManager(proc.NewTable(), nil, nil)
	m.Start(ctx, []dev.Node{{Name: "wlan0", Compatible: "test,wifi"}})
	if _, err := m.Get(ctx, "wlan0"); err != nil {
		t.Fatal(err)
	}
	out := &syncBuf{}
	term := tty.New(make(chan byte), out, false)
	defer term.Close()
	env := Env{TTY: term, Dev: m}
	if err := wifiCmd(ctx, env, nil, []string{"scan"}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "GoDeep") || !strings.Contains(s, "WPA2") {
		t.Fatalf("scan:\n%s", s)
	}
	if err := wifiCmd(ctx, env, nil, []string{"join", "GoDeep", "secret"}); err != nil {
		t.Fatal(err)
	}
	if radio.joined != "GoDeep" {
		t.Fatalf("joined %q", radio.joined)
	}
}

func TestWifiVerdict(t *testing.T) {
	cases := []struct {
		pcie, wlan, want string
	}{
		{"", "", "did not come up"},
		{"port0 (port 0): power on, no link", "", "no port trained"},
		{"port0 (port 0): link up after 12ms", "host 00:00.0 106b:1000", "not on the bus"},
		{"port0 (port 0): link up after 12ms\nwlan0 01:00.0 14e4:4433", "BCM4387 rev 2: probed, no firmware in the image", "no Wi-Fi firmware"},
		{"port0 (port 0): link already up (m1n1)", "BCM4387 rev 2: firmware boot timed out (sharedPtr=0x0)", "boot protocol"},
		{"port0 (port 0): link up after 1ms", "BCM4387 rev 2: brcmfmac: clm: ioctl 262 timed out", "ring protocol"},
		{"port0 (port 0): link up after 1ms", "BCM4387 rev 2: up 02:00:00:00:00:01, not associated", "firmware booted"},
	}
	for _, c := range cases {
		got := wifiVerdict(c.pcie, c.wlan)
		if !strings.Contains(got, c.want) {
			t.Errorf("pcie %q wlan %q\n got %q\n want substring %q", c.pcie, c.wlan, got, c.want)
		}
	}
}

type lineList []string

func (l lineList) Devices() []string { return []string(l) }

func TestWifiCheck(t *testing.T) {
	pcie := &fakeFeature{name: "pcie"}
	dev.Register(dev.Driver{Compatible: "test,wifi-features", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(fakeFeatures{pcie})
		<-ctx.Done()
		return nil
	}})
	dev.Register(dev.Driver{Compatible: "test,pcie0", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(lineList{"wifi (port 0): link up after 12ms", "wlan0 01:00.0 14e4:4433 class 028000"})
		<-ctx.Done()
		return nil
	}})
	dev.Register(dev.Driver{Compatible: "test,wlan0", Run: func(ctx context.Context, d *dev.Device) error {
		d.Ready(lineList{"BCM4387 rev 2 pkg 1 (PCI 14e4:4433, 4 AXI cores): firmware boot timed out (sharedPtr=0x0)"})
		<-ctx.Done()
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := dev.NewManager(proc.NewTable(), nil, nil)
	m.Start(ctx, []dev.Node{
		{Name: "features", Compatible: "test,wifi-features"},
		{Name: "pcie0", Compatible: "test,pcie0"},
		{Name: "wlan0", Compatible: "test,wlan0"},
	})
	for _, name := range []string{"features", "pcie0", "wlan0"} {
		if _, err := m.Get(ctx, name); err != nil {
			t.Fatal(name, err)
		}
	}
	out := &syncBuf{}
	term := tty.New(make(chan byte), out, false)
	defer term.Close()
	if err := wifiCmd(ctx, Env{TTY: term, Dev: m}, nil, []string{"check"}); err != nil {
		t.Fatal(err)
	}
	if !pcie.on {
		t.Fatal("wifi check did not enable pcie")
	}
	s := out.String()
	if !strings.Contains(s, "link up after 12ms") || !strings.Contains(s, "boot protocol") {
		t.Fatalf("check:\n%s", s)
	}
}
