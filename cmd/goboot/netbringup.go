//go:build godeep

package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/board/goboot"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/smc"
	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/netdev"
	"godeep/kernel/proc"
	"godeep/net/netstack"
	"godeep/pkg/goboot/netbringup"
	"godeep/pkg/goboot/netslot"
)

func init() {
	window := func(base uint64) mmio.Regs { return mmio.Window{Base: base} }
	dev.Register(smc.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }, nil))
	dev.Register(pcie.Driver(window))
	dev.Register(brcmfmac.DriverWith(window, wifiCalForNet))
}

// wifiCal holds the prepared tree's brcm,cal-blob for brcmfmac.
var wifiCal []byte

func wifiCalForNet() []byte { return append([]byte(nil), wifiCal...) }

// netSession is a live Wi-Fi + netstack bring-up for netload.
type netSession struct {
	cancel context.CancelFunc
	stack  *netstack.Stack
	addr   string
}

func (s *netSession) Close() {
	if s == nil {
		return
	}
	if s.stack != nil {
		s.stack.Close()
	}
	if s.cancel != nil {
		s.cancel()
	}
}

// loadNetConfig reads Wi-Fi credentials from BOOTGODEEP1 (wifi.conf, then
// networks.json). Empty Config means none found.
func loadNetConfig(d *disk) (netbringup.Config, string, error) {
	if b, err := d.ReadFile(netslot.Label1, netbringup.ConfRel); err == nil {
		c, err := netbringup.ParseConf(b)
		if err != nil {
			return netbringup.Config{}, netbringup.ConfRel, err
		}
		return c, netslot.Label1 + ":" + netbringup.ConfRel, nil
	}
	if b, err := d.ReadFile(netslot.Label1, netbringup.NetworksJSONRel); err == nil {
		c, err := netbringup.ParseNetworksJSON(b)
		if err != nil {
			return netbringup.Config{}, netbringup.NetworksJSONRel, err
		}
		return c, netslot.Label1 + ":" + netbringup.NetworksJSONRel, nil
	}
	return netbringup.Config{}, "", nil
}

// prepareNetPlan builds the FDT and assessed plan (host-checkable pieces).
func prepareNetPlan(pl *platform, cfg netbringup.Config, from string) (*fdt.Node, netbringup.Plan, error) {
	fw := netbringup.CheckFirmware()
	fdtRoot, res, err := netbringup.PrepareTree(netbringup.PrepareInput{
		ADT: pl.tree, BootArgs: pl.ba, Compat: pl.compat(),
	})
	if err != nil {
		return nil, netbringup.Assess(cfg, from, fw, nil), err
	}
	info := netbringup.InspectTree(fdtRoot, res.Notes)
	return fdtRoot, netbringup.Assess(cfg, from, fw, info), nil
}

// wifiRadio is the Connect + NIC surface brcmfmac publishes after firmware boot.
type wifiRadio interface {
	netdev.NIC
	Connect(ctx context.Context, ssid, passphrase string) error
}

// bringUpNet starts SMC → PCIe → brcmfmac, joins cfg, runs DHCP, and
// installs the stdlib net hooks so net.Listen works for netload.
func bringUpNet(pl *platform, cfg netbringup.Config, root *fdt.Node) (*netSession, error) {
	if cfg.SSID == "" {
		return nil, errors.New("netbringup: no SSID")
	}
	if cfg.Transport == netbringup.TransportTailscale {
		return nil, errors.New("netbringup: transport=tailscale not started in GoBoot yet; use lan")
	}
	nodes, err := netbringup.DeviceNodes(root)
	if err != nil {
		return nil, err
	}
	wifiCal = netbringup.WifiCalBlob(root)

	ctx, cancel := context.WithCancel(context.Background())
	sess := &netSession{cancel: cancel}
	mgr := dev.NewManager(proc.NewTable(), nil, goboot.DMA())
	mgr.SetLog(writerFunc(func(p []byte) (int, error) {
		say("%s", string(p))
		return len(p), nil
	}))
	mgr.Start(ctx, nodes)

	radio, name, err := waitWiFi(ctx, mgr, 45*time.Second)
	if err != nil {
		sess.Close()
		return nil, fmt.Errorf("wifi: %w", err)
	}
	say("netbringup: %s ready; joining %q\n", name, cfg.SSID)
	if err := radio.Connect(ctx, cfg.SSID, cfg.Passphrase); err != nil {
		sess.Close()
		return nil, fmt.Errorf("wifi join %q: %w", cfg.SSID, err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		if l, ok := radio.(netdev.Link); !ok || l.LinkUp() {
			break
		}
		if time.Now().After(deadline) {
			sess.Close()
			return nil, fmt.Errorf("wifi join %q: no link-up in 60s (wrong passphrase or out of range)", cfg.SSID)
		}
		select {
		case <-ctx.Done():
			sess.Close()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}

	st, err := netstack.New(radio, netstack.Config{})
	if err != nil {
		sess.Close()
		return nil, err
	}
	sess.stack = st
	tab := proc.NewTable()
	tab.Spawn(ctx, 0, proc.Spec{Name: "goboot-netstack", Main: func(ctx context.Context, p *proc.Proc) error {
		p.Go(func(ctx context.Context) { _ = st.RunRX(ctx) })
		p.Go(func(ctx context.Context) { st.RunTX(ctx) })
		<-ctx.Done()
		return nil
	}})

	dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
	lease, err := st.DHCP(dctx)
	dcancel()
	if err != nil {
		sess.Close()
		return nil, fmt.Errorf("dhcp: %w", err)
	}
	sess.addr = lease.Addr.String()
	say("netbringup: DHCP %s on %s (ssid %q)\n", sess.addr, name, cfg.SSID)
	st.InstallStdNet()
	return sess, nil
}

func waitWiFi(ctx context.Context, mgr *dev.Manager, wait time.Duration) (wifiRadio, string, error) {
	deadline := time.Now().Add(wait)
	for {
		for _, s := range mgr.List() {
			if s.State != dev.Ready {
				continue
			}
			if r, ok := s.Service.(wifiRadio); ok {
				return r, s.Name, nil
			}
		}
		if time.Now().After(deadline) {
			var lines []string
			for _, s := range mgr.List() {
				err := ""
				if s.Err != nil {
					err = ": " + s.Err.Error()
				}
				lines = append(lines, fmt.Sprintf("%s state=%s svc=%T%s", s.Name, s.State, s.Service, err))
			}
			return nil, "", fmt.Errorf("no Wi-Fi NIC after %s (%v)", wait, lines)
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
