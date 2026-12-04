//go:build linux && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"godeep/apps/sh"
)

// NetworkManager is the host's saved Wi-Fi networks as NetworkManager
// keeps them (Omarchy: NetworkManager with the iwd backend), read with
// nmcli. NetworkManager gives a desktop user the secrets of connections
// they may use, so no sudo is needed. It is godeep's sh.HostWiFi.
type NetworkManager struct{}

func hostWiFi() sh.HostWiFi {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return nil
	}
	return NetworkManager{}
}

func (NetworkManager) Source() string { return "NetworkManager" }

// Networks lists every saved Wi-Fi connection: its SSID and, for WPA-PSK,
// its passphrase. Other kinds (802.1X, WEP, OWE, ...) come back with Skip
// set: godeep joins open and WPA2-PSK networks only. A WPA3 (SAE)
// connection keeps its passphrase too, since most WPA3 access points also
// take WPA2-PSK (transition mode).
func (NetworkManager) Networks(ctx context.Context) ([]sh.HostNetwork, error) {
	list, err := nmcli(ctx, "-t", "-f", "NAME,UUID,TYPE,ACTIVE", "connection", "show")
	if err != nil {
		return nil, err
	}
	var out []sh.HostNetwork
	for _, line := range strings.Split(list, "\n") {
		f := SplitTerse(line)
		if len(f) != 4 || f[2] != "802-11-wireless" {
			continue
		}
		h := sh.HostNetwork{Name: f[0], Active: f[3] == "yes"}
		get := func(field string, secret bool) (string, error) {
			args := []string{"-g", field, "connection", "show", "uuid", f[1]}
			if secret {
				args = append([]string{"-s"}, args...)
			}
			v, err := nmcli(ctx, args...)
			return UnescapeTerse(v), err
		}
		if h.Network.SSID, err = get("802-11-wireless.ssid", false); err != nil {
			return nil, err
		}
		km, err := get("802-11-wireless-security.key-mgmt", false)
		if err != nil {
			return nil, err
		}
		switch km {
		case "":
			// open
		case "wpa-psk", "sae":
			if h.Network.Passphrase, err = get("802-11-wireless-security.psk", true); err != nil {
				return nil, err
			}
			if h.Network.Passphrase == "" {
				h.Skip = "NetworkManager gave no passphrase (stored in a keyring agent, or not yours: try sudo)"
			}
		default:
			h.Skip = "uses " + km + "; godeep joins open and WPA2-PSK networks only"
		}
		out = append(out, h)
	}
	return out, nil
}

func nmcli(ctx context.Context, args ...string) (string, error) {
	b, err := exec.CommandContext(ctx, "nmcli", args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("nmcli %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return strings.TrimRight(string(b), "\n"), nil
}
