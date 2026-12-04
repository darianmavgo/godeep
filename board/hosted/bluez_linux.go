//go:build linux && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"godeep/apps/sh"
	"godeep/net/bluetooth"
)

// BlueZ is the host's Bluetooth bonds as BlueZ keeps them:
// DIR/ADAPTER/DEVICE/info, keys included. It is godeep's
// sh.HostBluetooth. BlueZ makes the directory root's alone (0700), so
// reading it needs godeep-hosted run with sudo.
type BlueZ struct{ Dir string }

func hostBluetooth() sh.HostBluetooth {
	if _, err := os.Stat("/var/lib/bluetooth"); err != nil && !errors.Is(err, fs.ErrPermission) {
		return nil
	}
	return BlueZ{Dir: "/var/lib/bluetooth"}
}

func (z BlueZ) Source() string { return "BlueZ (" + z.Dir + ")" }

// Bonds lists every device of every adapter; one without keys (seen but
// never paired) comes back with Skip set.
func (z BlueZ) Bonds(ctx context.Context) ([]sh.HostBond, error) {
	adapters, err := os.ReadDir(z.Dir)
	if errors.Is(err, fs.ErrPermission) {
		return nil, fmt.Errorf("%w: BlueZ keeps bond keys readable by root only; run godeep-hosted with sudo for bt export", err)
	}
	if err != nil {
		return nil, err
	}
	var out []sh.HostBond
	for _, a := range adapters {
		if !a.IsDir() || !isAddr(a.Name()) {
			continue
		}
		devs, err := os.ReadDir(filepath.Join(z.Dir, a.Name()))
		if err != nil {
			return nil, err
		}
		for _, d := range devs {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !d.IsDir() || !isAddr(d.Name()) {
				continue
			}
			info, err := os.ReadFile(filepath.Join(z.Dir, a.Name(), d.Name(), "info"))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			h := sh.HostBond{Adapter: a.Name()}
			if h.Bond, err = bluetooth.ParseBlueZInfo(d.Name(), info); err != nil {
				h.Bond.Addr, h.Skip = d.Name(), err.Error()
			}
			out = append(out, h)
		}
	}
	return out, nil
}

// isAddr: "34:B1:EB:F3:26:12" (BlueZ's directory names; cache and
// settings are not).
func isAddr(s string) bool { return len(s) == 17 && strings.Count(s, ":") == 5 }
