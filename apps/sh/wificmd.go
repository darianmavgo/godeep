package sh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// wifiRadio is the booted BCM4387. The shell talks to it through the device
// service, the same way it talks to a display.
type wifiRadio interface {
	Scan(ctx context.Context) ([]brcmfmac.BSS, error)
	Connect(ctx context.Context, ssid, passphrase string) error
	Disconnect(ctx context.Context) error
	GiveUp(ctx context.Context) error
	SetPower(ctx context.Context, on bool) error
	Snapshot() brcmfmac.WiFiSnap
	Devices() []string
}

func wifiCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 1 && args[0] == "check" {
		return wifiCheck(ctx, env)
	}
	if len(args) > 0 && args[0] == "save" { // needs no radio
		if len(args) < 2 {
			return errors.New("usage: wifi save SSID [PASSPHRASE]")
		}
		n := brcmfmac.Network{SSID: args[1], Passphrase: strings.Join(args[2:], " ")}
		if err := saveNetwork(ctx, env, n); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "saved %s in %s; wifi auto joins it at boot\n", n.SSID, savedNetworks)
		return nil
	}
	if len(args) > 0 && args[0] == "export" { // needs no radio
		return wifiExport(ctx, env, args[1:])
	}
	if len(args) > 0 && args[0] == "import" {
		if len(args) != 2 {
			return errors.New(wifiExportUsage)
		}
		return wifiImport(ctx, env, args[1])
	}
	if len(args) == 1 && (args[0] == "on" || args[0] == "off") {
		return setRadios(ctx, env, func(r *radiosPref) { r.WiFiOff = args[0] == "off" })
	}
	if len(args) > 0 && args[0] == "forget" {
		if len(args) != 2 {
			return errors.New("usage: wifi forget SSID")
		}
		return forgetNetwork(ctx, env, args[1])
	}
	if len(args) > 0 && args[0] == "auto" {
		if len(args) != 1 {
			return errors.New("usage: wifi auto")
		}
		return wifiAuto(ctx, env)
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
		fmt.Fprintln(w, "SSID\tBSSID\tBAND\tCH\tRSSI\tSECURITY")
		for _, b := range list {
			fmt.Fprintf(w, "%s\t%s\t%d GHz\t%d\t%d\t%s\n", printable(b.SSID), net.HardwareAddr(b.BSSID[:]), b.Band, b.Channel, b.RSSI, b.Security)
		}
		return w.Flush()
	case "join":
		if len(args) < 2 {
			return errors.New("usage: wifi join SSID [PASSPHRASE]")
		}
		if radio == nil {
			return errors.New(probed)
		}
		n := brcmfmac.Network{SSID: args[1], Passphrase: strings.Join(args[2:], " ")}
		if n.Passphrase == "" { // a saved network needs none
			if saved, err := loadNetworks(ctx, env); err == nil {
				for _, s := range saved {
					if s.SSID == n.SSID {
						n = s
					}
				}
			}
		}
		if err := joinNetwork(ctx, env, n, true); err != nil {
			return err
		}
		_ = applyNet(ctx, env)
		fmt.Fprintf(env.out(), "joined %s\n", printable(n.SSID))
		return nil
	case "leave":
		if len(args) != 1 {
			return errors.New("usage: wifi leave")
		}
		if radio == nil {
			return errors.New(probed)
		}
		return radio.Disconnect(ctx)
	default:
		return errors.New("usage: wifi [check | scan | join SSID [PASSPHRASE] | leave | on | off | forget SSID | auto | save SSID [PASSPHRASE] | export [TARGET...] | import SOURCE]")
	}
}

// Saved networks live in godeep's settings database on GODEEPDATA
// (pkg/settings: GODEEPDATA:godeep/godeep.db, namespace wifi.networks),
// written by `wifi save`, `wifi export` / `wifi import` and, from
// Omarchy, tools/wifinet. Passphrases are
// in the clear there, like the Bluetooth keys beside them. legacyNetworks
// is the JSON file used before 2026-12-04, imported once.
const (
	savedNetworks  = "GODEEPDATA:godeep/godeep.db"
	legacyNetworks = "godeep/wifi/networks.json"
)

func loadNetworks(ctx context.Context, env Env) ([]brcmfmac.Network, error) {
	vol, err := godeepData(ctx, env)
	if err != nil {
		return nil, err
	}
	if err := importLegacy(ctx, vol, settings.WiFiNetworks, legacyNetworks, func(data []byte) (map[string]any, error) {
		ns, err := brcmfmac.DecodeNetworks(data)
		m := map[string]any{}
		for _, n := range ns {
			m[n.SSID] = n
		}
		return m, err
	}); err != nil {
		return nil, err
	}
	items, err := settings.Open(vol).List(ctx, settings.WiFiNetworks)
	if err != nil {
		return nil, err
	}
	return settings.Decode[brcmfmac.Network](items)
}

func saveNetwork(ctx context.Context, env Env, n brcmfmac.Network) error {
	if _, err := brcmfmac.EncodeNetworks([]brcmfmac.Network{n}); err != nil { // validates
		return err
	}
	vol, err := godeepData(ctx, env)
	if err != nil {
		return err
	}
	if _, err := loadNetworks(ctx, env); err != nil { // the legacy file first
		return err
	}
	return settings.Open(vol).Put(ctx, settings.WiFiNetworks, n.SSID, n)
}

// wifiAuto joins a saved network from godeep.db: the strongest in range,
// or with a single saved network (or a scan that fails), that one. It is
// in the Mac's boot autorun, so it ends with one line that says plainly
// whether this boot is on Wi-Fi, which network, and that the network came
// from the database (wifiBanner).
func wifiAuto(ctx context.Context, env Env) error {
	// Wait briefly at early boot for GODEEPDATA (godeep.db) and wlan0 firmware.
	var saved []brcmfmac.Network
	var err error
	waitEnd := time.Now().Add(10 * time.Second)
	for {
		if st, derr := godeepDB(ctx, env); derr == nil && deskPref(ctx, st, "radios", radiosPref{}).WiFiOff {
			fmt.Fprintln(env.out(), "==> Wi-Fi: turned off (wifi on)")
			return nil
		}
		saved, err = loadNetworks(ctx, env)
		if err == nil {
			break
		}
		if time.Now().After(waitEnd) || ctx.Err() != nil {
			return wifiBanner(env, "", fmt.Errorf("can't read the saved networks: %w", err))
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if len(saved) == 0 {
		return wifiBanner(env, "", errors.New("no saved networks (wifi save SSID PASS, or make native from Omarchy)"))
	}
	var radio wifiRadio
	var probed string
	for {
		radio, _, probed, err = findWifi(env)
		if err == nil && radio != nil {
			break
		}
		if time.Now().After(waitEnd) || ctx.Err() != nil {
			if err == nil && radio == nil {
				err = errors.New(probed)
			}
			return wifiBanner(env, saved[0].SSID, fmt.Errorf("no radio: %w", err))
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// If wlan0 is already associated with a saved network (e.g. startd running
	// wifi auto after early boot autorun already joined), keep the live link
	// instead of scanning and re-associating.
	if snap := radio.Snapshot(); snap.Associated && snap.SSID != "" {
		for _, s := range saved {
			if s.SSID == snap.SSID {
				_ = applyNet(ctx, env)
				return wifiBanner(env, snap.SSID, nil, wifiAddr(ctx, env))
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	n := saved[0]
	if len(saved) > 1 {
		if seen, err := radio.Scan(ctx); err == nil && len(seen) > 0 {
			p, ok := brcmfmac.PickNetwork(saved, seen)
			if !ok {
				return wifiBanner(env, saved[0].SSID, fmt.Errorf("none of the %d saved networks is in range", len(saved)))
			}
			n = p
		}
	}
	fmt.Fprintf(env.out(), "wifi auto: joining %s (saved in %s, wifi_networks)\n", n.SSID, savedNetworks)
	if err := radio.Connect(ctx, n.SSID, n.Passphrase); err != nil {
		return wifiBanner(env, n.SSID, err)
	}
	// Connect only asks the firmware; the link-up event says it worked
	if a, ok := radio.(interface{ Associated() bool }); ok {
		if !pollUntil(ctx, a.Associated) {
			if f := radio.Snapshot().Failed; f != "" {
				return wifiBanner(env, n.SSID, errors.New(f))
			}
			return wifiBanner(env, n.SSID, errors.New("the access point never accepted the join (no link-up event in 60 s: wrong passphrase, or out of range)"))
		}
	}
	_ = applyNet(ctx, env) // its own address or name servers, if any
	return wifiBanner(env, n.SSID, nil, wifiAddr(ctx, env))
}

// wifiBanner is wifi auto's last word, made to be seen in a boot log:
//
//	==> Wi-Fi: CONNECTED to patrick-eero (saved in GODEEPDATA:godeep/godeep.db, table wifi_networks), address 192.168.4.31/22
//	==> Wi-Fi: NOT connected to patrick-eero (saved in GODEEPDATA:godeep/godeep.db, table wifi_networks): no radio: ...
func wifiBanner(env Env, ssid string, err error, addr ...string) error {
	from := "(saved in " + savedNetworks + ", table wifi_networks)"
	switch {
	case err == nil:
		a := "waiting for an address (DHCP)"
		if len(addr) > 0 && addr[0] != "" {
			a = "address " + addr[0]
		}
		fmt.Fprintf(env.out(), "==> Wi-Fi: CONNECTED to %s %s, %s\n", ssid, from, a)
		return nil
	case ssid == "":
		fmt.Fprintf(env.out(), "==> Wi-Fi: NOT connected: %v\n", err)
	default:
		fmt.Fprintf(env.out(), "==> Wi-Fi: NOT connected to %s %s: %v\n", ssid, from, err)
	}
	return fmt.Errorf("wifi auto: %w", err)
}

// pollUntil polls cond until it holds or ctx ends.
func pollUntil(ctx context.Context, cond func() bool) bool {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for !cond() {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		}
	}
	return true
}

// wifiAddr waits up to 20 s for an address the stack did not already
// have. The USB gadget's link-local is valid before Wi-Fi joins, and
// reporting it said the network was 169.254.15.15 (console 2026-12-14).
// "" if no new address arrives: the banner then says it is waiting for DHCP.
func wifiAddr(ctx context.Context, env Env) string {
	if env.Net == nil {
		return ""
	}
	n, err := cap.Underlying(ctx, env.Net)
	if err != nil {
		return ""
	}
	a, ok := n.(interface{ Addr() netip.Prefix })
	if !ok {
		return ""
	}
	prev := a.Addr()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var got string
	if pollUntil(ctx, func() bool {
		s, ok := freshAddr(prev, a.Addr())
		got = s
		return ok
	}) {
		return got
	}
	return ""
}

// freshAddr is the address to report for a join. The prefix the stack
// already had is some other link.
func freshAddr(prev, cur netip.Prefix) (string, bool) {
	if !cur.IsValid() || cur == prev {
		return "", false
	}
	return cur.String(), true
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
		return "the bus and the chip answered. This image has no Wi-Fi firmware (make firmware-wifi, then rebuild)."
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
