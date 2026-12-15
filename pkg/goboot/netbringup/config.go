package netbringup

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"

	"godeep/drivers/broadcom/brcmfmac"
)

// ConfRel is the Wi-Fi credentials file on a GoDeep boot partition
// (BOOTGODEEP1:godeep/wifi.conf). Plain text so a destation can drop it
// without opening godeep.db.
const ConfRel = "godeep/wifi.conf"

// NetworksJSONRel is the older JSON list (same format as wifi export /
// networks.json before settings). Checked after wifi.conf.
const NetworksJSONRel = "godeep/wifi/networks.json"

// Transport is how the destation reaches GoBoot once the radio is up.
type Transport string

const (
	// TransportLAN is DHCP on the joined Wi-Fi (default). Destation uses
	// the lease address or mDNS/hostname once known.
	TransportLAN Transport = "lan"
	// TransportTailscale is reserved: tsnet after DHCP. Not started by
	// this package until Darian chooses it and auth is decided.
	TransportTailscale Transport = "tailscale"
)

// Config is what GoBoot needs before it can Listen :5650 on Wi-Fi.
type Config struct {
	SSID       string
	Passphrase string // empty: open network
	Transport  Transport
}

// ParseConf reads wifi.conf:
//
//	ssid=MyNetwork
//	passphrase=secret
//	# transport=lan   (default) or tailscale (not started yet)
//
// Blank lines and # comments are ignored. Keys are case-insensitive.
func ParseConf(data []byte) (Config, error) {
	c := Config{Transport: TransportLAN}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return Config{}, fmt.Errorf("wifi.conf: bad line %q (want key=value)", line)
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "ssid":
			c.SSID = v
		case "passphrase", "password", "psk":
			c.Passphrase = v
		case "transport":
			switch Transport(strings.ToLower(v)) {
			case TransportLAN, TransportTailscale, "":
				if v == "" {
					c.Transport = TransportLAN
				} else {
					c.Transport = Transport(strings.ToLower(v))
				}
			default:
				return Config{}, fmt.Errorf("wifi.conf: unknown transport %q (lan or tailscale)", v)
			}
		default:
			return Config{}, fmt.Errorf("wifi.conf: unknown key %q", k)
		}
	}
	if err := sc.Err(); err != nil {
		return Config{}, err
	}
	if err := c.check(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// FromNetwork picks the first saved network (wifi auto style: caller may
// sort by scan RSSI later). Empty list is an error.
func FromNetwork(n brcmfmac.Network) (Config, error) {
	c := Config{SSID: n.SSID, Passphrase: n.Passphrase, Transport: TransportLAN}
	return c, c.check()
}

// ParseNetworksJSON decodes the legacy networks.json and returns the first
// network as Config (GoBoot joins one SSID for netload).
func ParseNetworksJSON(data []byte) (Config, error) {
	ns, err := brcmfmac.DecodeNetworks(data)
	if err != nil {
		return Config{}, err
	}
	if len(ns) == 0 {
		return Config{}, fmt.Errorf("wifi networks: none saved")
	}
	return FromNetwork(ns[0])
}

func (c Config) check() error {
	if c.SSID == "" || len(c.SSID) > 32 {
		return fmt.Errorf("wifi: bad SSID %q", c.SSID)
	}
	if p := len(c.Passphrase); p != 0 && (p < 8 || p > 63) {
		return fmt.Errorf("wifi: passphrase for %q must be 8–63 characters (or empty for open)", c.SSID)
	}
	if c.Transport == "" {
		c.Transport = TransportLAN
	}
	switch c.Transport {
	case TransportLAN, TransportTailscale:
	default:
		return fmt.Errorf("wifi: unknown transport %q", c.Transport)
	}
	return nil
}

// FormatConf writes a wifi.conf body (for destation helpers / docs).
func FormatConf(c Config) string {
	var b strings.Builder
	b.WriteString("# GoBoot netload Wi-Fi (BOOTGODEEP1:godeep/wifi.conf)\n")
	fmt.Fprintf(&b, "ssid=%s\n", c.SSID)
	if c.Passphrase != "" {
		fmt.Fprintf(&b, "passphrase=%s\n", c.Passphrase)
	}
	if c.Transport != "" && c.Transport != TransportLAN {
		fmt.Fprintf(&b, "transport=%s\n", c.Transport)
	}
	return b.String()
}
