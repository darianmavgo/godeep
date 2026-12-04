package sh

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/pkg/settings"
)

// HostWiFi is the host OS's saved Wi-Fi networks, a capability the board
// passes in (Board.HostWiFi): godeep-hosted on Linux reads NetworkManager
// (board/hosted). nil everywhere else, the Mac and Parallels included.
type HostWiFi interface {
	// Source names where the networks come from, for messages.
	Source() string
	// Networks lists every saved Wi-Fi network, those godeep can't join
	// too (with Skip saying why).
	Networks(ctx context.Context) ([]HostNetwork, error)
}

// HostNetwork is one network the host has saved.
type HostNetwork struct {
	Name    string // the host's name for it (NetworkManager connection id)
	Active  bool   // the host is on it now
	Network brcmfmac.Network
	Skip    string // non-empty: godeep can't use it (enterprise, WEP, ...), and why
}

const wifiExportUsage = `usage: wifi export [TARGET...]   save every Wi-Fi network the host knows (godeep-hosted on Linux)
       wifi import SOURCE        merge the networks of another settings database into GODEEPDATA's
TARGET, SOURCE: a volume (its godeep/godeep.db) or VOLUME:PATH (a .db file of its own).
wifi export with no TARGET writes GODEEPDATA and, when mounted, MACDATA (the Mac's GODEEPDATA).`

// wifiExport copies the host's saved networks into settings databases: by
// default hosted godeep's own GODEEPDATA and, when the board mounted it,
// MACDATA, the Mac's GODEEPDATA partition (Omarchy: /mnt/godeepdata), so
// godeep native's `wifi auto` joins them at its next boot with nothing
// more to do. Each database gets them in one transaction.
func wifiExport(ctx context.Context, env Env, targets []string) error {
	if env.HostWiFi == nil {
		return errors.New("wifi export: this godeep has no host Wi-Fi to read (it runs in godeep-hosted on Linux, with NetworkManager)")
	}
	hn, err := env.HostWiFi.Networks(ctx)
	if err != nil {
		return fmt.Errorf("wifi export: %s: %w", env.HostWiFi.Source(), err)
	}
	out := env.out()
	nets := map[string]any{}
	for _, h := range hn {
		if h.Skip == "" {
			if _, err := brcmfmac.EncodeNetworks([]brcmfmac.Network{h.Network}); err != nil { // validates
				h.Skip = err.Error()
			}
		}
		if h.Skip != "" {
			fmt.Fprintf(out, "skip  %s: %s\n", h.Name, h.Skip)
			continue
		}
		sec := "open"
		if h.Network.Passphrase != "" {
			sec = "WPA2-PSK"
		}
		active := ""
		if h.Active {
			active = ", active"
		}
		fmt.Fprintf(out, "found %s (%s%s)\n", h.Network.SSID, sec, active)
		nets[h.Network.SSID] = h.Network
	}
	if len(nets) == 0 {
		return fmt.Errorf("wifi export: %s has no network godeep can join (%d saved)", env.HostWiFi.Source(), len(hn))
	}
	return exportTo(ctx, env, "wifi export", targets, settings.WiFiNetworks, nets, "network(s)", "wifi_networks")
}

// exportTo puts items into namespace ns of every target's settings
// database, one transaction each. No targets: GODEEPDATA and, when the
// hosted board mounted the Mac's partition, MACDATA.
func exportTo(ctx context.Context, env Env, cmd string, targets []string, ns string, items map[string]any, what, view string) error {
	if len(targets) == 0 {
		targets = []string{"GODEEPDATA"}
		if _, err := env.FS.Open(ctx, "MACDATA"); err == nil {
			targets = append(targets, "MACDATA")
		}
	}
	var errs []error
	for _, t := range targets {
		st, err := settingsAt(ctx, env, t)
		if err == nil {
			err = st.PutAll(ctx, ns, items)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %s: %w%s", cmd, t, err, writeHint(t, err)))
			continue
		}
		where := t // as mounted here (st.Path() has the host directory's name)
		if !strings.ContainsAny(t, ":/") {
			where += ":" + settings.File
		}
		fmt.Fprintf(env.out(), "saved %d %s in %s (%s)\n", len(items), what, where, view)
	}
	return errors.Join(errs...)
}

// writeHint explains the usual reason the Mac's partition can't be
// written from Omarchy.
func writeHint(target string, err error) string {
	if strings.HasPrefix(target, "MACDATA") && strings.Contains(strings.ToLower(err.Error()), "permission") {
		return " (/mnt/godeepdata is root's: run sudo tools/omarchy/nosudo.sh once)"
	}
	return ""
}

// wifiImport merges the saved networks of another settings database (one
// wifi export wrote, or a godeep.db copied from another machine) into
// GODEEPDATA's; networks with the same SSID take the imported passphrase.
func wifiImport(ctx context.Context, env Env, source string) error {
	src, err := settingsAt(ctx, env, source)
	if err != nil {
		return err
	}
	dst, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if src.Path() == dst.Path() {
		return fmt.Errorf("wifi import: %s is GODEEPDATA's own database", src.Path())
	}
	items, err := src.List(ctx, settings.WiFiNetworks)
	if err != nil {
		return fmt.Errorf("wifi import: %s: %w", src.Path(), err)
	}
	ns, err := settings.Decode[brcmfmac.Network](items)
	if err != nil {
		return fmt.Errorf("wifi import: %s: %w", src.Path(), err)
	}
	if len(ns) == 0 {
		return fmt.Errorf("wifi import: %s has no saved networks", src.Path())
	}
	if _, err := brcmfmac.EncodeNetworks(ns); err != nil { // validates
		return fmt.Errorf("wifi import: %s: %w", src.Path(), err)
	}
	if _, err := loadNetworks(ctx, env); err != nil { // the legacy file first
		return err
	}
	m := map[string]any{}
	names := make([]string, 0, len(ns))
	for _, n := range ns {
		m[n.SSID] = n
		names = append(names, n.SSID)
	}
	if err := dst.PutAll(ctx, settings.WiFiNetworks, m); err != nil {
		return err
	}
	sort.Strings(names)
	fmt.Fprintf(env.out(), "imported %s from %s into %s; wifi auto joins them at boot\n", strings.Join(names, ", "), src.Path(), dst.Path())
	return nil
}

// settingsAt is the settings database named by arg: a volume name means
// its godeep/godeep.db; VOLUME:PATH (or a path) a database file of its own.
func settingsAt(ctx context.Context, env Env, arg string) (*settings.Store, error) {
	if env.FS == nil {
		return nil, errors.New("no filesystems")
	}
	if arg != "" && !strings.ContainsAny(arg, ":/") {
		vol, err := env.FS.Open(ctx, arg)
		if err != nil {
			return nil, err
		}
		return settings.Open(vol), nil
	}
	vol, rel, isRoot, err := resolveShellPath(env, arg)
	if err != nil {
		return nil, err
	}
	v, err := env.FS.Open(ctx, vol)
	if err != nil {
		return nil, err
	}
	if isRoot {
		return settings.Open(v), nil
	}
	return settings.OpenFile(v, rel), nil
}
