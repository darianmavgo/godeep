package sh

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/net/bluetooth"
	"godeep/pkg/settings"
)

// Bonds live in godeep's settings database on GODEEPDATA
// (pkg/settings: GODEEPDATA:godeep/godeep.db, namespace bluetooth.bonds),
// which godeep and Linux (tools/btbond) both write. The keys in it let
// anyone with the partition impersonate this Mac to the bonded devices
// (or decrypt captured traffic), the same trust as BlueZ's
// /var/lib/bluetooth. legacyBonds is the JSON file used before
// 2026-12-04: imported into the database once, then renamed .imported.
const legacyBonds = "godeep/bt/bonds.json"

const btUsage = `usage: bt [status | ui | scan [SECONDS] | pair ADDR [NAME] | connect ADDR | disconnect ADDR |
          forget ADDR | bonds | load [VOLUME:PATH.json] | import ADDR VOLUME:PATH | export [TARGET...]]
  bonds are kept in GODEEPDATA:godeep/godeep.db (SQLite); load PATH.json adds a JSON bonds file
  export (godeep-hosted on Linux, with sudo): every BlueZ bond into GODEEPDATA and MACDATA (the Mac's), or TARGET
  scan lists LE and BR/EDR (classic) devices; pair one it found (classic ones by the last scan)
  ui opens the Bluetooth devices & pairing window on the desktop`

func btCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if len(args) > 0 && args[0] == "export" { // needs no controller
		return btExport(ctx, env, args[1:])
	}
	if len(args) > 0 && args[0] == "ui" {
		if env.OpenGio == nil {
			return errors.New("bt ui: requires the desktop")
		}
		return openBTWindow(ctx, env, p, env.OpenGio)
	}
	h, err := findBluetooth(ctx, env)
	if err != nil {
		return err
	}
	out := env.out()
	if len(args) == 0 || args[0] != "load" {
		// Bring saved bonds back from real GODEEPDATA (UseStore is a no-op if
		// the same volume is already bound, and upgrades cleanly from memfs).
		_ = btUseStore(ctx, env, h)
	}
	if len(args) == 0 || args[0] == "status" {
		fmt.Fprint(out, h.Status())
		return nil
	}
	addrArg := func() (bluetooth.Addr, error) {
		if len(args) < 2 {
			return bluetooth.Addr{}, errors.New(btUsage)
		}
		a, err := bluetooth.ParseAddr(args[1])
		if err != nil {
			return a, err
		}
		for _, b := range h.Bonds() { // a bond knows the address type
			if strings.EqualFold(b.Addr, a.String()) {
				a.Random = b.AddrType == "random"
			}
		}
		return a, nil
	}
	switch args[0] {
	case "scan":
		d := 10 * time.Second
		if len(args) > 1 {
			s, err := strconv.Atoi(args[1])
			if err != nil || s <= 0 || s > 120 {
				return errors.New("usage: bt scan [SECONDS (1-120)]")
			}
			d = time.Duration(s) * time.Second
		}
		fmt.Fprintf(out, "scanning %v (^C stops)...\n", d)
		list, err := h.Scan(ctx, d)
		if err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(out, "nothing advertised")
		}
		for _, a := range list {
			fmt.Fprintln(out, a)
		}
		return nil
	case "pair":
		a, err := addrArg()
		if err != nil {
			return err
		}
		if err := btUseStore(ctx, env, h); err != nil {
			fmt.Fprintf(out, "bt: %v (the bond lasts until reboot)\n", err)
		}
		name := strings.Join(args[2:], " ")
		if name == "" {
			name = btNameFromScan(h, a)
		}
		how := a.TypeName()
		for _, adv := range h.LastScan() {
			if adv.Addr.B == a.B && adv.Classic {
				how = "BR/EDR"
			}
		}
		fmt.Fprintf(out, "pairing with %s (%s); put it in pairing mode if it isn't...\n", a, how)
		pctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		b, err := h.Pair(pctx, a, name, btAgent{env: env, out: out})
		if b != nil {
			kind := "LE legacy"
			switch {
			case b.Classic() && b.SC:
				kind = "BR/EDR Secure Connections"
			case b.Classic():
				kind = "BR/EDR"
			case b.SC:
				kind = "LE Secure Connections"
			}
			how := "Just Works"
			if b.Auth {
				how = "authenticated"
			}
			fmt.Fprintf(out, "paired with %s %s (%s, %s)\n", b.Addr, b.Name, kind, how)
		}
		return err
	case "connect":
		a, err := addrArg()
		if err != nil {
			return err
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		fmt.Fprintf(out, "connecting to %s (move it if it's asleep)...\n", a)
		if err := h.Connect(cctx, a); err != nil {
			return err
		}
		fmt.Fprint(out, h.Status())
		return nil
	case "disconnect":
		a, err := addrArg()
		if err != nil {
			return err
		}
		return h.Disconnect(ctx, a)
	case "forget":
		a, err := addrArg()
		if err != nil {
			return err
		}
		return h.Forget(ctx, a)
	case "bonds":
		for _, b := range h.Bonds() {
			sc := "legacy"
			if b.SC {
				sc = "SC"
			}
			if b.Auth {
				sc += "+auth"
			}
			fmt.Fprintf(out, "%s %-6s %-6s %-12s %s\n", b.Addr, b.AddrType, sc, b.From, b.Name)
		}
		return nil
	case "load":
		if err := btUseStore(ctx, env, h); err != nil {
			return err
		}
		if len(args) > 1 { // a JSON bonds file (tools/btbond -json, or an old bonds.json)
			fsys, rel, err := openPath(ctx, env, args[1])
			if err != nil {
				return err
			}
			data, err := fs.ReadFile(fsys, rel)
			if err != nil {
				return err
			}
			bs, err := bluetooth.DecodeBonds(data)
			if err != nil {
				return err
			}
			for _, b := range bs {
				if err := h.AddBond(ctx, b); err != nil {
					return fmt.Errorf("%s: %w", b.Addr, err)
				}
			}
		}
		fmt.Fprintf(out, "%d bonds\n", len(h.Bonds()))
		return nil
	case "import":
		if len(args) != 3 {
			return errors.New("usage: bt import ADDR VOLUME:PATH (a BlueZ /var/lib/bluetooth/ADAPTER/ADDR/info file)")
		}
		a, err := addrArg()
		if err != nil {
			return err
		}
		fsys, rel, err := openPath(ctx, env, args[2])
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		b, err := bluetooth.ParseBlueZInfo(a.String(), data)
		if err != nil {
			return err
		}
		if err := btUseStore(ctx, env, h); err != nil {
			fmt.Fprintf(out, "bt: %v (the bond lasts until reboot)\n", err)
		}
		if err := h.AddBond(ctx, b); err != nil && !strings.Contains(err.Error(), "no bond store") {
			return err
		}
		fmt.Fprintf(out, "imported %s %s; it connects when it next advertises (move it)\n", b.Addr, b.Name)
		return nil
	}
	return errors.New(btUsage)
}

// btAgent answers pairing on the terminal: it shows passkeys and asks
// for confirmation or a passkey there.
type btAgent struct {
	env Env
	out io.Writer
}

func (a btAgent) DisplayPasskey(peer bluetooth.Addr, k uint32) {
	fmt.Fprintf(a.out, "type %06d on %s, then Enter\n", k, peer)
}

func (a btAgent) Confirm(ctx context.Context, peer bluetooth.Addr, n uint32) (bool, error) {
	fmt.Fprintf(a.out, "does %s show %06d? [y/n] ", peer, n)
	line, err := a.line(ctx)
	if err != nil {
		return false, err
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y"), nil
}

func (a btAgent) EnterPasskey(ctx context.Context, peer bluetooth.Addr) (uint32, error) {
	fmt.Fprintf(a.out, "passkey %s shows: ", peer)
	line, err := a.line(ctx)
	if err != nil {
		return 0, err
	}
	k, err := strconv.ParseUint(strings.TrimSpace(line), 10, 32)
	if err != nil || k > 999999 {
		return 0, fmt.Errorf("bt: %q is not a six-digit passkey", strings.TrimSpace(line))
	}
	return uint32(k), nil
}

func (a btAgent) line(ctx context.Context) (string, error) {
	if a.env.In != nil {
		r := bufio.NewReader(a.env.In)
		return r.ReadString('\n')
	}
	if a.env.TTY == nil {
		return "", errors.New("bt: no terminal to ask on")
	}
	return a.env.TTY.ReadLine(ctx)
}

// findBluetooth is the first Bluetooth host among the devices. The
// controller is still booting firmware for a while after the PCI function
// appears; the boot autorun's `bt` waits that out so the saved bonds are
// loaded and the mouse connects when it is moved. A controller that has
// already failed is reported at once.
func findBluetooth(ctx context.Context, env Env) (*bluetooth.Host, error) {
	deadline := time.Now().Add(30 * time.Second)
	for {
		h, pending, err := lookupBluetooth(env)
		if err == nil || !pending {
			return h, err
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		t := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func lookupBluetooth(env Env) (*bluetooth.Host, bool, error) {
	if env.Dev == nil {
		return nil, false, errors.New("no devices")
	}
	var btWhy, pcieWhy string
	pending := false
	for _, s := range env.Dev.List() {
		if h, ok := s.Service.(*bluetooth.Host); ok {
			return h, false, nil
		}
		isBT := strings.HasPrefix(s.Name, "bt") || strings.HasPrefix(s.Name, "bluetooth")
		isPCIe := strings.HasPrefix(s.Name, "pcie")
		if !isBT && !isPCIe {
			continue
		}
		switch s.State {
		case dev.Starting, dev.Waiting, dev.Restarting:
			pending = true
		case dev.Failed:
			if isBT {
				btWhy = fmt.Sprintf(": %s: %v", s.Name, s.Err)
			} else if isPCIe {
				pcieWhy = fmt.Sprintf(": %s: %v", s.Name, s.Err)
			}
		}
	}
	if btWhy != "" {
		return nil, false, errors.New("no Bluetooth controller" + btWhy)
	}
	if pending {
		return nil, true, errors.New("no Bluetooth controller (still starting)")
	}
	if pcieWhy != "" {
		return nil, false, errors.New("no Bluetooth controller" + pcieWhy)
	}
	return nil, false, errors.New("no Bluetooth controller")
}

func btNameFromScan(h *bluetooth.Host, a bluetooth.Addr) string {
	for _, adv := range h.LastScan() {
		if adv.Addr.B == a.B && adv.Name != "" {
			return adv.Name
		}
	}
	for _, b := range h.Bonds() {
		if strings.EqualFold(b.Addr, a.String()) && b.Name != "" {
			return b.Name
		}
	}
	return ""
}

// btUseStore points the host at the settings database on GODEEPDATA and
// loads its bonds. While NVMe is still booting, avoid pinning the store to
// the temporary empty memfs fallback.
func btUseStore(ctx context.Context, env Env, h *bluetooth.Host) error {
	vol, err := waitGodeepData(ctx, env, 5*time.Second)
	if err != nil {
		return err
	}
	if vol.Type() == "memfs" && env.Dev != nil {
		if pending, _ := storageBootState(env.Dev); pending {
			return errors.New("GODEEPDATA still mounting")
		}
	}
	return h.UseStore(ctx, settingsBonds{vol: vol})
}

// settingsBonds keeps bonds in the settings database, one row per device
// keyed by address. A comparable value (the volume), so UseStore loads it
// once.
type settingsBonds struct{ vol vfs.Volume }

func (b settingsBonds) Load(ctx context.Context) ([]bluetooth.Bond, error) {
	st := settings.Open(b.vol)
	if err := importLegacy(ctx, b.vol, settings.BluetoothBonds, legacyBonds, func(data []byte) (map[string]any, error) {
		bs, err := bluetooth.DecodeBonds(data)
		m := map[string]any{}
		for _, x := range bs {
			m[x.Addr] = x
		}
		return m, err
	}); err != nil {
		return nil, err
	}
	items, err := st.List(ctx, settings.BluetoothBonds)
	if err != nil {
		return nil, err
	}
	return settings.Decode[bluetooth.Bond](items)
}

func (b settingsBonds) Save(ctx context.Context, bonds []bluetooth.Bond) error {
	m := map[string]any{}
	for _, x := range bonds {
		m[x.Addr] = x
	}
	return settings.Open(b.vol).Replace(ctx, settings.BluetoothBonds, m)
}
