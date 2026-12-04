package brcmfmac

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// Network is a saved Wi-Fi network: what `wifi auto` joins at boot.
type Network struct {
	SSID       string `json:"ssid"`
	Passphrase string `json:"passphrase,omitempty"` // WPA2-PSK; empty: open
}

// Saved networks are kept in godeep's SQLite database (pkg/settings,
// namespace wifi.networks, view wifi_networks), one row per SSID.
// DecodeNetworks and EncodeNetworks are the JSON file format used before
// it (GODEEPDATA:godeep/wifi/networks.json), which `wifi` imports once.
// Passphrases are in the clear either way, readable by anything that
// mounts the FAT partition.
func DecodeNetworks(data []byte) ([]Network, error) {
	var f struct {
		Networks []Network `json:"networks"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("wifi networks: %w", err)
	}
	for _, n := range f.Networks {
		if err := n.check(); err != nil {
			return nil, err
		}
	}
	return f.Networks, nil
}

func EncodeNetworks(ns []Network) ([]byte, error) {
	for _, n := range ns {
		if err := n.check(); err != nil {
			return nil, err
		}
	}
	b, err := json.MarshalIndent(struct {
		Networks []Network `json:"networks"`
	}{ns}, "", "  ")
	return append(b, '\n'), err
}

// MergeNetwork adds n, replacing a saved network with the same SSID.
func MergeNetwork(ns []Network, n Network) []Network {
	out := []Network{n}
	for _, o := range ns {
		if o.SSID != n.SSID {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SSID < out[j].SSID })
	return out
}

func (n Network) check() error {
	if n.SSID == "" || len(n.SSID) > 32 {
		return fmt.Errorf("wifi networks: bad SSID %q", n.SSID)
	}
	if p := len(n.Passphrase); p != 0 && (p < 8 || p > 63) {
		return errors.New("wifi networks: " + n.SSID + ": a WPA2 passphrase has 8 to 63 characters")
	}
	return nil
}

// PickNetwork chooses which saved network to join from a scan: the
// strongest one in range. ok is false when none is.
func PickNetwork(saved []Network, seen []BSS) (Network, bool) {
	best, bestRSSI, found := Network{}, 0, false
	for _, n := range saved {
		for _, b := range seen {
			if b.SSID == n.SSID && (!found || int(b.RSSI) > bestRSSI) {
				best, bestRSSI, found = n, int(b.RSSI), true
			}
		}
	}
	return best, found
}
