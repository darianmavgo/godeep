package sh

import (
	"context"
	"errors"
	"fmt"

	"godeep/net/bluetooth"
	"godeep/pkg/settings"
)

// HostBluetooth is the host OS's Bluetooth bonds, a capability the board
// passes in (Board.HostBluetooth): godeep-hosted on Linux reads BlueZ's
// /var/lib/bluetooth (board/hosted). nil everywhere else.
type HostBluetooth interface {
	Source() string
	Bonds(ctx context.Context) ([]HostBond, error)
}

// HostBond is one device the host has bonded with.
type HostBond struct {
	Adapter string // the host controller's address
	Bond    bluetooth.Bond
	Skip    string // non-empty: no usable keys, and why
}

// btExport copies the host's bonds into settings databases (exportTo:
// GODEEPDATA and, when mounted, MACDATA, the Mac's partition), so a device
// paired under Linux on this Mac connects under godeep native without
// pairing again (both use the Mac's controller and its public address).
// It needs no Bluetooth controller of its own.
func btExport(ctx context.Context, env Env, targets []string) error {
	if env.HostBluetooth == nil {
		return errors.New("bt export: this godeep has no host Bluetooth to read (it runs in godeep-hosted on Linux, with BlueZ)")
	}
	hb, err := env.HostBluetooth.Bonds(ctx)
	if err != nil {
		return fmt.Errorf("bt export: %s: %w", env.HostBluetooth.Source(), err)
	}
	out := env.out()
	bonds := map[string]any{}
	for _, h := range hb {
		if h.Skip != "" {
			fmt.Fprintf(out, "skip  %s %s: %s\n", h.Bond.Addr, h.Bond.Name, h.Skip)
			continue
		}
		kind := h.Bond.AddrType
		if h.Bond.Classic() {
			kind = "BR/EDR"
		}
		fmt.Fprintf(out, "found %s %s (%s, adapter %s)\n", h.Bond.Addr, h.Bond.Name, kind, h.Adapter)
		bonds[h.Bond.Addr] = h.Bond
	}
	if len(bonds) == 0 {
		return fmt.Errorf("bt export: %s has no bond with keys (%d devices)", env.HostBluetooth.Source(), len(hb))
	}
	return exportTo(ctx, env, "bt export", targets, settings.BluetoothBonds, bonds, "bond(s)", "bluetooth_bonds")
}
