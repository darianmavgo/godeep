// Command wifinet saves a Wi-Fi network Linux knows (NetworkManager) into
// godeep's settings database, so `wifi auto` at boot joins the same
// network:
//
//	go build -o bin/linux-arm64/wifinet ./tools/wifinet
//	bin/linux-arm64/wifinet                    # the active connection, into /mnt/godeepdata/godeep/godeep.db
//	bin/linux-arm64/wifinet -data DIR NAME     # a named connection, another GODEEPDATA
//
// It asks nmcli for the connection's SSID and WPA2 passphrase and puts
// them in the database (pkg/settings, namespace wifi.networks), replacing
// that SSID's. The passphrase is in the clear there: anyone who can read
// the partition can read it. No sudo needed once tools/omarchy/nosudo.sh
// has made GODEEPDATA yours (NetworkManager gives the user its secrets).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"godeep/board/hosted"
	"godeep/drivers/broadcom/brcmfmac"
	"godeep/pkg/settings"
)

func main() {
	out := flag.String("data", "/mnt/godeepdata", "GODEEPDATA's mount point (the database is godeep/godeep.db in it)")
	flag.Parse()
	if flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "usage: wifinet [-data DIR] [NETWORKMANAGER-CONNECTION]")
		os.Exit(2)
	}
	if err := run(*out, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "wifinet:", err)
		os.Exit(1)
	}
}

func nmcli(args ...string) (string, error) {
	b, err := exec.Command("nmcli", args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("nmcli %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return strings.TrimRight(string(b), "\n"), nil
}

func run(out, conn string) error {
	if conn == "" { // the active Wi-Fi connection
		list, err := nmcli("-t", "-f", "NAME,TYPE", "connection", "show", "--active")
		if err != nil {
			return err
		}
		for _, l := range strings.Split(list, "\n") {
			if name, ok := strings.CutSuffix(l, ":802-11-wireless"); ok {
				conn = strings.ReplaceAll(name, `\:`, ":")
				break
			}
		}
		if conn == "" {
			return errors.New("no active Wi-Fi connection (name one)")
		}
	}
	ssid, err := nmcli("-g", "802-11-wireless.ssid", "connection", "show", conn)
	if err != nil {
		return err
	}
	keyMgmt, _ := nmcli("-g", "802-11-wireless-security.key-mgmt", "connection", "show", conn)
	n := brcmfmac.Network{SSID: ssid}
	switch keyMgmt {
	case "":
		// open network
	case "wpa-psk":
		if n.Passphrase, err = nmcli("-s", "-g", "802-11-wireless-security.psk", "connection", "show", conn); err != nil {
			return err
		}
		if n.Passphrase == "" {
			return errors.New("NetworkManager gave no passphrase (run with sudo)")
		}
	default:
		return fmt.Errorf("%s uses %s; godeep joins open and WPA2-PSK networks only", ssid, keyMgmt)
	}
	if _, err := brcmfmac.EncodeNetworks([]brcmfmac.Network{n}); err != nil { // validates
		return err
	}
	vol, err := hosted.OpenHostDir(out)
	if err != nil {
		return err
	}
	if err := settings.Open(vol).Put(context.Background(), settings.WiFiNetworks, n.SSID, n); err != nil {
		return err
	}
	fmt.Printf("saved %s (%s) in %s\n", ssid, map[bool]string{true: "WPA2-PSK", false: "open"}[n.Passphrase != ""], filepath.Join(out, settings.File))
	return nil
}
