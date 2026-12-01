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
