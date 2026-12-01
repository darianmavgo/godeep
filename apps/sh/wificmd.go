package sh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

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
	if len(args) == 1 && args[0] == "check" {
		return wifiCheck(ctx, env)
	}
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
		return errors.New("usage: wifi [check | scan | join SSID [PASSPHRASE] | leave]")
	}
}

// wifiCheck turns the internal PCIe root complex on, then reports whether
// the link and the BCM4387 answered. It does not join a network.
func wifiCheck(ctx context.Context, env Env) error {
	if env.Dev == nil {
		return errors.New("no devices")
	}
	for _, f := range boardFeatures(env) {
		if f.Name() != "pcie" {
			continue
		}
		if f.State() == "off" {
			if err := f.Enable(ctx); err != nil {
				fmt.Fprintf(env.out(), "pcie: %v\n", err)
				fmt.Fprintf(env.out(), "wifi: PCIe did not turn on (%v).\n", err)
				return nil
			}
			fmt.Fprintf(env.out(), "pcie: %s\n", f.State())
		}
		break
	}
	wait, cancel := context.WithTimeout(ctx, 8*time.Second)
	pcie, pcieErr := waitDevice(wait, env.Dev, "pcie0")
	cancel()
	if pcieErr == nil {
		fmt.Fprintf(env.out(), "pcie0: %s\n", statusInfo(pcie))
	} else {
		fmt.Fprintf(env.out(), "pcie0: %v\n", pcieErr)
	}
	wait, cancel = context.WithTimeout(ctx, 8*time.Second)
	wlan, wlanErr := waitWifi(wait, env.Dev)
	cancel()
	wlanInfo := ""
	if wlanErr == nil {
		wlanInfo = statusInfo(wlan)
		fmt.Fprintf(env.out(), "wlan0: %s\n", wlanInfo)
	} else {
		fmt.Fprintf(env.out(), "wlan0: %v\n", wlanErr)
	}
	pcieInfo := ""
	if pcieErr == nil {
		pcieInfo = statusInfo(pcie)
	}
	fmt.Fprintf(env.out(), "wifi: %s\n", wifiVerdict(pcieInfo, wlanInfo))
	return nil
}

func waitDevice(ctx context.Context, m *dev.Manager, name string) (dev.Status, error) {
	for {
		for _, s := range m.List() {
			if s.Name == name && (s.State == dev.Ready || s.State == dev.Failed) {
				return s, nil
			}
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return dev.Status{}, fmt.Errorf("%s: not ready", name)
		}
	}
}

// waitWifi waits until wlan0 is ready and has finished the firmware boot
// wait, or until ctx ends. "probed, booting firmware" is the state published
// before that wait.
func waitWifi(ctx context.Context, m *dev.Manager) (dev.Status, error) {
	var last dev.Status
	seen := false
	for {
		for _, s := range m.List() {
			if s.Name != "wlan0" || (s.State != dev.Ready && s.State != dev.Failed) {
				continue
			}
			last, seen = s, true
			info := statusInfo(s)
			if s.State == dev.Failed || !strings.Contains(info, "booting firmware") {
				return s, nil
			}
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			if seen {
				return last, nil
			}
			return dev.Status{}, errors.New("wlan0: not ready")
		}
	}
}

func statusInfo(s dev.Status) string {
	if s.Err != nil {
		return s.Err.Error()
	}
	if l, ok := s.Service.(dev.Lister); ok {
		return strings.Join(l.Devices(), "; ")
	}
	return string(s.State)
}

// wifiVerdict is the one-line reading of a PCIe link line and a wlan0 line.
func wifiVerdict(pcieInfo, wlanInfo string) string {
	link := strings.Contains(pcieInfo, "link up") || strings.Contains(pcieInfo, "link already up")
	chip := strings.Contains(pcieInfo, "14e4:4433") || strings.Contains(wlanInfo, "BCM")
	switch {
	case pcieInfo == "" && wlanInfo == "":
		return "PCIe did not come up, and wlan0 never appeared."
	case pcieInfo != "" && !link:
		return "PCIe is on, but no port trained a link."
	case link && !chip:
		return "the PCIe link is up, but the BCM4387 (14e4:4433) is not on the bus."
	case strings.Contains(wlanInfo, "no firmware"):
		return "the bus and the chip answered. This image has no Wi-Fi firmware (make wififw, then rebuild)."
	case strings.Contains(wlanInfo, "BAR2"):
		return "the chip answered on the bus. Its TCM window (BAR2) is missing, so firmware cannot be loaded."
	case strings.Contains(wlanInfo, "firmware boot timed out") || strings.Contains(wlanInfo, "sharedPtr"):
		return "the bus and the chip answered. Firmware did not finish its handshake. That is the boot protocol, not the card."
	case strings.Contains(wlanInfo, "ioctl") || strings.Contains(wlanInfo, "clm:") || strings.Contains(wlanInfo, "txcap:"):
		return "the bus is up and firmware started. A control message then failed. That is the ring protocol, not the card."
	case strings.Contains(wlanInfo, "booting firmware"):
		return "the bus and the chip answered. Firmware is still booting; run lsdev wlan0 again."
	case strings.Contains(wlanInfo, "not associated") || strings.Contains(wlanInfo, "firmware booted") || strings.Contains(wlanInfo, "connected"):
		return "the bus is up and the firmware booted. The radio has not joined a network (wifi join)."
	case chip:
		return "the chip answered (" + oneLine(wlanInfo) + ")."
	default:
		return "no Wi-Fi reading yet."
	}
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 120 {
		return s[:120]
	}
	return s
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
