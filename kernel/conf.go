package kernel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"godeep/kernel/block"
	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/net/netstack"
	"godeep/pkg/settings"
)

// godeep.conf: settings on the board's data volume (the FAT32 partition
// labelled LogLabel, GODEEPDATA on the Mac), editable from macOS, read at
// boot even when the volume is read-only:
//
//	# comments
//	net = fd00::50/64        static IPv6 address (beside link-local and SLAAC)
//	gateway = fe80::1
//	dns = fd00::1            repeatable
//	ntp = time.apple.com     time server (off: none)
//	run = lsdev usb          a shell command run at boot, repeatable
//
// After those, rc, if there is one, runs as a shell script (source:
// variables, ;, &&, ||, test...).
//
// Both live in godeep's SQLite database (pkg/settings: config files
// "godeep.conf" and "rc" in GODEEPDATA:godeep/godeep.db, the config_files
// view), like everything else godeep keeps. A godeep/godeep.conf or
// godeep/rc file dropped on the volume from macOS or Linux is imported
// into the database at boot (replacing the stored one) and renamed
// .imported; `settings cat godeep.conf` and `settings put godeep.conf
// VOLUME:PATH` read and change them from godeep. On a read-only volume the
// files are used as they are.
const (
	confFile = "godeep/godeep.conf"
	rcFile   = "godeep/rc"
	confName = "godeep.conf" // their names in config.files
	rcName   = "rc"
)

// ConfWait is how long confd looks for the data volume (USB sticks and the
// Mac's SSD take a few seconds to appear).
const ConfWait = 30 * time.Second

// Conf is a parsed godeep.conf.
type Conf struct {
	Net  netstack.Config // Addr invalid: not set
	NTP  string
	Run  []string
	Errs []string // lines that didn't parse
}

// ParseConf reads godeep.conf's "key = value" lines.
func ParseConf(r io.Reader) Conf {
	var c Conf
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		bad := func(why string) { c.Errs = append(c.Errs, fmt.Sprintf("line %d: %s", n, why)) }
		if !ok || v == "" {
			bad("not key = value")
			continue
		}
		switch strings.ToLower(k) {
		case "net":
			p, err := netip.ParsePrefix(v)
			if err != nil || !p.Addr().Is6() || p.Addr().Is4In6() {
				bad("net: want an IPv6 address/prefix, like fd00::50/64 (ipv6only build)")
				continue
			}
			c.Net.Addr = p
		case "gateway":
			a, err := netip.ParseAddr(v)
			if err != nil {
				bad("gateway: " + err.Error())
				continue
			}
			c.Net.Gateway = a
		case "dns":
			a, err := netip.ParseAddr(v)
			if err != nil {
				bad("dns: " + err.Error())
				continue
			}
			c.Net.DNS = append(c.Net.DNS, a)
		case "ntp":
			c.NTP = v
		case "run":
			c.Run = append(c.Run, v)
		default:
			bad("unknown setting " + k)
		}
	}
	return c
}

// confd finds godeep.conf and applies it: the network (pinned), the time
// server, then the boot commands.
type confd struct {
	label string
	mgr   *dev.Manager
	fs    *vfs.NS
	log   io.Writer
	net   *cap.PendingNet
	clock *wallClock
	run   func(ctx context.Context, line string) // runs a shell command

	once sync.Once
}

// find returns the data volume (labelled c.label) that holds godeep.db,
// godeep.conf or rc.
func (c *confd) find(ctx context.Context) (name string, vol vfs.Volume, found bool) {
	for disk, d := range vfs.Disks(c.mgr) {
		parts, _, err := block.Partitions(ctx, d)
		if err != nil {
			continue
		}
		for _, p := range parts {
			if block.FAT32Label(ctx, p) != c.label {
				continue
			}
			name := fmt.Sprintf("%sp%d", disk, p.Index)
			v, err := c.fs.Open(ctx, name)
			if err != nil {
				continue
			}
			for _, f := range []string{settings.File, confFile, rcFile} {
				if _, err := fs.Stat(v, f); err == nil {
					return name, v, true
				}
			}
		}
	}
	return "", nil, false
}

// configFiles imports dropped godeep.conf/rc files into the database and
// returns both from it (nil: none). On a read-only volume, or if the
// database can't be used, the files themselves.
func configFiles(ctx context.Context, vol vfs.Volume, log io.Writer) (conf, rc []byte, from string) {
	st := settings.Open(vol)
	for _, f := range []struct{ file, name string }{{confFile, confName}, {rcFile, rcName}} {
		ok, err := st.ImportFile(ctx, f.file, settings.ConfigFiles, true, func(b []byte) (map[string]any, error) {
			if !utf8.Valid(b) {
				return nil, errors.New("not UTF-8 text")
			}
			return map[string]any{f.name: string(b)}, nil
		})
		if err != nil {
			fmt.Fprintf(log, "confd: %s: %v\n", f.file, err)
		} else if ok {
			fmt.Fprintf(log, "confd: %s imported into %s (config file %s)\n", f.file, st.Path(), f.name)
		}
	}
	conf, okc, errc := st.ReadConfig(ctx, confName)
	rc, okr, errr := st.ReadConfig(ctx, rcName)
	if errc == nil && errr == nil && (okc || okr) {
		if !okc {
			conf = nil
		}
		if !okr {
			rc = nil
		}
		return conf, rc, st.Path()
	}
	if err := errors.Join(errc, errr); err != nil {
		fmt.Fprintf(log, "confd: %v; using the files\n", err)
	}
	conf, _ = fs.ReadFile(vol, confFile) // read-only volume: not imported
	rc, _ = fs.ReadFile(vol, rcFile)
	return conf, rc, vol.Label() + ":" + "godeep/"
}

func (c *confd) start(ctx context.Context, tab *proc.Table) {
	tab.Spawn(ctx, 0, proc.Spec{Name: "confd", Main: func(ctx context.Context, p *proc.Proc) error {
		deadline := time.Now().Add(ConfWait)
		for {
			if name, vol, ok := c.find(ctx); ok {
				conf, rc, from := configFiles(ctx, vol, c.log)
				if conf != nil {
					c.apply(ctx, from, ParseConf(strings.NewReader(string(conf))))
				}
				if rc != nil {
					fmt.Fprintf(c.log, "confd: rc from %s\n", from)
					c.runScript(ctx, name, rc)
				}
				return nil
			}
			if time.Now().After(deadline) {
				return nil // no conf: defaults
			}
			t := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil
			case <-t.C:
			}
		}
	}})
}

// runScript runs rc: from the database (source settings:rc reads it
// there), or, when it is only a file, that file.
func (c *confd) runScript(ctx context.Context, vol string, rc []byte) {
	if v, err := c.fs.Open(ctx, "GODEEPDATA"); err == nil {
		if b, ok, _ := settings.Open(v).ReadConfig(ctx, rcName); ok && string(b) == string(rc) {
			c.run(ctx, "source settings:"+rcName)
			return
		}
	}
	c.run(ctx, fmt.Sprintf("source %s:/%s", vol, rcFile))
}

type pinner interface {
	Pin(cfg netstack.Config, source string) error
}

func (c *confd) apply(ctx context.Context, from string, cf Conf) {
	n := 0
	if cf.Net.Addr.IsValid() {
		n++
	}
	if cf.NTP != "" {
		n++
	}
	fmt.Fprintf(c.log, "confd: godeep.conf (%s): %d settings, %d commands\n", from, n, len(cf.Run))
	for _, e := range cf.Errs {
		fmt.Fprintf(c.log, "confd: %s\n", e)
	}
	if cf.Net.Addr.IsValid() && c.net != nil {
		if st, err := c.net.Wait(ctx); err == nil {
			if p, ok := st.(pinner); ok {
				if err := p.Pin(cf.Net, "static (godeep.conf)"); err != nil {
					fmt.Fprintf(c.log, "confd: net: %v\n", err)
				} else {
					fmt.Fprintf(c.log, "confd: network set to %s\n", cf.Net.Addr)
				}
			}
		}
	}
	if cf.NTP != "" && c.clock != nil {
		c.clock.setServer(cf.NTP)
	}
	for _, line := range cf.Run {
		fmt.Fprintf(c.log, "confd: run %s\n", line)
		c.run(ctx, line)
	}
}
