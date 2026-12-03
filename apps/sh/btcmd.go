package sh

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/net/bluetooth"
)

// defaultBonds is where bonds live on the Mac: the FAT data partition
// both godeep and macOS/Linux can read. The keys in it let anyone with the
// file impersonate this Mac to the bonded devices (or decrypt captured
// traffic), the same trust as BlueZ's /var/lib/bluetooth.
const defaultBonds = "GODEEPDATA:godeep/bt/bonds.json"

const btUsage = `usage: bt [status | scan [SECONDS] | pair ADDR [NAME] | connect ADDR | disconnect ADDR |
          forget ADDR | bonds | load [VOLUME:PATH] | import ADDR VOLUME:PATH]`

func btCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	h, err := findBluetooth(env)
	if err != nil {
		return err
	}
	out := env.out()
	if !h.HasStore() && (len(args) == 0 || args[0] != "load") {
		// the first bt after boot brings the saved bonds back (a missing
		// file is no bonds; a volume that isn't there is said by bt load)
		btUseStore(ctx, env, h, "")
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
		if err := btUseStore(ctx, env, h, ""); err != nil {
			fmt.Fprintf(out, "bt: %v (the bond lasts until reboot)\n", err)
		}
		name := strings.Join(args[2:], " ")
		if name == "" {
			name = btNameFromScan(h, a)
		}
		fmt.Fprintf(out, "pairing with %s (%s); put it in pairing mode if it isn't...\n", a, a.TypeName())
		pctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		b, err := h.Pair(pctx, a, name)
		if b != nil {
			kind := "legacy"
			if b.SC {
				kind = "LE Secure Connections"
			}
			fmt.Fprintf(out, "paired with %s %s (%s, Just Works)\n", b.Addr, b.Name, kind)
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
			fmt.Fprintf(out, "%s %-6s %-6s %-12s %s\n", b.Addr, b.AddrType, sc, b.From, b.Name)
		}
		return nil
	case "load":
		p := ""
		if len(args) > 1 {
			p = args[1]
		}
		if err := btUseStore(ctx, env, h, p); err != nil {
			return err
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
		if err := btUseStore(ctx, env, h, ""); err != nil {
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

// findBluetooth is the first Bluetooth host among the devices.
func findBluetooth(env Env) (*bluetooth.Host, error) {
	if env.Dev == nil {
		return nil, errors.New("no devices")
	}
	var why string
	for _, s := range env.Dev.List() {
		if h, ok := s.Service.(*bluetooth.Host); ok {
			return h, nil
		}
		if strings.HasPrefix(s.Name, "bt") && s.Err != nil {
			why = fmt.Sprintf(": %s: %v", s.Name, s.Err)
		}
	}
	return nil, errors.New("no Bluetooth controller" + why)
}

func btNameFromScan(h *bluetooth.Host, a bluetooth.Addr) string {
	for _, b := range h.Bonds() {
		if strings.EqualFold(b.Addr, a.String()) {
			return b.Name
		}
	}
	return ""
}

// btUseStore points the host at a bonds file (default defaultBonds) and
// loads it. A missing file is an empty one; its directory is made on the
// first save.
func btUseStore(ctx context.Context, env Env, h *bluetooth.Host, p string) error {
	if p == "" {
		p = defaultBonds
	}
	return h.UseStore(ctx, &volumeBonds{env: env, path: p})
}

type volumeBonds struct {
	env  Env
	path string
}

func (v *volumeBonds) Load(ctx context.Context) ([]bluetooth.Bond, error) {
	fsys, rel, err := openPath(ctx, v.env, v.path)
	if err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(fsys, rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return bluetooth.DecodeBonds(data)
}

func (v *volumeBonds) Save(ctx context.Context, bonds []bluetooth.Bond) error {
	data, err := bluetooth.EncodeBonds(bonds)
	if err != nil {
		return err
	}
	w, rel, err := writable(ctx, v.env, v.path)
	if err != nil {
		return err
	}
	dir := ""
	for _, part := range strings.Split(path.Dir(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		dir = path.Join(dir, part)
		w.Mkdir(dir) // exists already: fine
	}
	return w.WriteFile(rel, data)
}
