package sh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
)

// wifiRadio is the booted BCM4387. The shell talks to it through the device
// service, the same way it talks to a display.
type wifiRadio interface {
	Scan(ctx context.Context) ([]brcmfmac.BSS, error)
	Connect(ctx context.Context, ssid, passphrase string) error
	Disconnect(ctx context.Context) error
	Devices() []string
}

func wifiCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	radio, name, probed, err := findWifi(env)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		if radio == nil {
			fmt.Fprintf(env.out(), "%s: %s\n", name, probed)
			return nil
		}
		fmt.Fprintf(env.out(), "%s: %s\n", name, strings.Join(radio.Devices(), "; "))
		return nil
	}
	switch args[0] {
	case "scan":
		if len(args) != 1 {
			return errors.New("usage: wifi scan")
		}
		if radio == nil {
			return errors.New(probed)
		}
		list, err := radio.Scan(ctx)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(env.out(), "no networks")
			return nil
		}
		w := table(env.out())
		fmt.Fprintln(w, "SSID\tBSSID\tCH\tRSSI\tSECURITY")
		for _, b := range list {
			sec := "open"
			if b.WPA2 {
				sec = "WPA2"
			}
			fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\n", b.SSID, net.HardwareAddr(b.BSSID[:]), b.Channel, b.RSSI, sec)
		}
		return w.Flush()
	case "join":
		if len(args) < 2 {
			return errors.New("usage: wifi join SSID [PASSPHRASE]")
		}
		if radio == nil {
			return errors.New(probed)
		}
		return radio.Connect(ctx, args[1], strings.Join(args[2:], " "))
	case "leave":
		if len(args) != 1 {
			return errors.New("usage: wifi leave")
		}
		if radio == nil {
			return errors.New(probed)
		}
		return radio.Disconnect(ctx)
	default:
		return errors.New("usage: wifi [scan | join SSID [PASSPHRASE] | leave]")
	}
}

func findWifi(env Env) (wifiRadio, string, string, error) {
	if env.Dev == nil {
		return nil, "", "", errors.New("no devices")
	}
	var name, probed string
	for _, s := range env.Dev.List() {
		if s.State != dev.Ready || s.Service == nil {
			continue
		}
		if r, ok := s.Service.(wifiRadio); ok {
			return r, s.Name, "", nil
		}
		l, ok := s.Service.(dev.Lister)
		if !ok {
			continue
		}
		for _, line := range l.Devices() {
			if strings.Contains(line, "BCM") || strings.Contains(line, "no firmware") {
				name, probed = s.Name, line
			}
		}
	}
	if probed != "" {
		return nil, name, probed, nil
	}
	return nil, "", "", errors.New("no Wi-Fi device (enable pcie, then a BCM4387)")
}
