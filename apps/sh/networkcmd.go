package sh

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/net/tailscale"
)

func init() {
	builtins["network"] = builtin{
		"network [status | ui | peers | scan | renew]: view and manage Local Network and Tailscale in one place",
		networkCmd,
	}
}

func networkCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "status":
		return networkStatusCmd(ctx, env)
	case "ui":
		if env.OpenGio != nil {
			return env.OpenGio(ctx, settingsTitle, newSettingsApp(env, "network", ""))
		}
		return networkStatusCmd(ctx, env)
	case "peers":
		return networkPeersCmd(ctx, env)
	case "scan":
		if env.GoShare != nil {
			env.GoShare.RefreshPeers(ctx)
		}
		if env.Tailscale != nil && env.Tailscale.Running() {
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_, _ = env.Tailscale.Status(rctx)
			cancel()
		}
		return networkPeersCmd(ctx, env)
	case "renew":
		return networkRenewCmd(ctx, env)
	default:
		return errors.New("usage: network [status | ui | peers | scan | renew]")
	}
}

func networkStatusCmd(ctx context.Context, env Env) error {
	out := env.out()
	ln := readLocalNetwork(ctx, env, true)
	fmt.Fprintln(out, "Local Network:")
	state := "offline"
	if ln.Up {
		state = "connected"
	}
	fmt.Fprintf(out, "  Name:       %s (%s)\n", printable(ln.Name), state)
	fmt.Fprintf(out, "  Address:    %s\n", orDash(ln.Addr))
	if ln.Router != "" {
		fmt.Fprintf(out, "  Router:     %s\n", ln.Router)
	}
	if ln.DNS != "" {
		fmt.Fprintf(out, "  DNS:        %s\n", ln.DNS)
	}
	if ln.Source != "" {
		fmt.Fprintf(out, "  Source:     %s\n", ln.Source)
	}
	if ln.NetWhy != "" && !ln.Up {
		fmt.Fprintf(out, "  Note:       %s\n", ln.NetWhy)
	}
	for _, ifc := range ln.Interfaces {
		line := fmt.Sprintf("  Interface:  %s (%s, %s)", ifc.Name, ifc.Kind, ifc.State)
		if ifc.Addr != "" {
			line += " " + ifc.Addr
		}
		if ifc.MAC != "" {
			line += " [" + ifc.MAC + "]"
		}
		if ifc.Details != "" && ifc.Addr == "" {
			line += " · " + ifc.Details
		}
		fmt.Fprintln(out, line)
	}
	fmt.Fprintf(out, "  LAN Peers:  %d\n", len(ln.LANPeers))

	fmt.Fprintln(out, "\nTailscale:")
	if env.Tailscale == nil {
		fmt.Fprintln(out, "  State:      unavailable (no network)")
		return nil
	}
	ts := env.Tailscale.Snapshot()
	saved, _ := loadTailscaleConfig(ctx, env)
	autoLabel := "off"
	if saved.Auto == "true" || (saved.Auto == "" && (saved.AuthKey != "" || env.Tailscale.HasSavedState())) {
		autoLabel = "on"
	}
	switch {
	case ts.Running:
		fmt.Fprintf(out, "  State:      connected\n")
		if ts.Status.TailnetName != "" {
			fmt.Fprintf(out, "  Tailnet:    %s\n", ts.Status.TailnetName)
		}
		if ts.Status.Self.HostName != "" {
			fmt.Fprintf(out, "  Hostname:   %s\n", ts.Status.Self.HostName)
		}
		if len(ts.Status.Self.IPs) > 0 {
			var ips []string
			for _, ip := range ts.Status.Self.IPs {
				ips = append(ips, ip.String())
			}
			fmt.Fprintf(out, "  Address:    %s\n", strings.Join(ips, ", "))
		}
		if ts.Status.Self.DNSName != "" {
			fmt.Fprintf(out, "  MagicDNS:   %s\n", strings.TrimSuffix(ts.Status.Self.DNSName, "."))
		}
		online := 0
		for _, p := range ts.Status.Peers {
			if p.Online {
				online++
			}
		}
		fmt.Fprintf(out, "  Peers:      %d online / %d total\n", online, len(ts.Status.Peers))
	case ts.AuthURL != "":
		fmt.Fprintf(out, "  State:      waiting for browser sign-in\n")
		fmt.Fprintf(out, "  AuthURL:    %s\n", ts.AuthURL)
	case ts.Starting:
		fmt.Fprintf(out, "  State:      connecting…\n")
	default:
		fmt.Fprintf(out, "  State:      disconnected\n")
		if saved.Hostname != "" {
			fmt.Fprintf(out, "  Hostname:   %s (saved)\n", saved.Hostname)
		}
		if ts.LastError != "" {
			fmt.Fprintf(out, "  LastError:  %s\n", ts.LastError)
		}
	}
	fmt.Fprintf(out, "  AutoStart:  %s\n", autoLabel)
	return nil
}

func networkPeersCmd(ctx context.Context, env Env) error {
	out := env.out()
	type row struct {
		name, network, ip, os, status string
		online                        bool
	}
	var rows []row
	ln := readLocalNetwork(ctx, env, true)
	for _, p := range ln.LANPeers {
		status := "offline"
		if p.Online {
			status = "online"
		}
		if p.Trusted {
			status += ", trusted"
		}
		rows = append(rows, row{
			name:    p.Name,
			network: "LAN",
			ip:      p.Addr,
			os:      p.OS,
			status:  status,
			online:  p.Online,
		})
	}
	if env.Tailscale != nil && env.Tailscale.Running() {
		ts := env.Tailscale.Snapshot()
		for _, p := range sortTailscalePeers(ts.Status.Peers) {
			ip := "-"
			if len(p.IPs) > 0 {
				ip = p.IPs[0].String()
			}
			status := "offline"
			if p.Online {
				status = "online"
			}
			if p.SameUser {
				status += ", same-user"
			}
			rows = append(rows, row{
				name:    firstNonEmpty(p.HostName, strings.TrimSuffix(p.DNSName, ".")),
				network: "Tailscale",
				ip:      ip,
				os:      p.OS,
				status:  status,
				online:  p.Online,
			})
		}
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "no peers discovered (try: network scan, or tailscale up)")
		return nil
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].online != rows[j].online {
			return rows[i].online
		}
		if rows[i].network != rows[j].network {
			return rows[i].network < rows[j].network
		}
		return strings.ToLower(rows[i].name) < strings.ToLower(rows[j].name)
	})
	w := table(out)
	fmt.Fprintln(w, "NAME\tNETWORK\tIP\tOS\tSTATUS")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.name, r.network, orDash(r.ip), orDash(r.os), r.status)
	}
	return w.Flush()
}

func networkRenewCmd(ctx context.Context, env Env) error {
	n, err := netStackNow(ctx, env)
	if err != nil {
		return err
	}
	r, ok := n.(dhcpRenewer)
	if !ok {
		return errors.New("network renew: DHCP renewal is not supported on this network stack")
	}
	if err := r.RenewDHCP(); err != nil {
		return err
	}
	fmt.Fprintln(env.out(), "network: requested DHCP lease renewal")
	return nil
}

var _ = tailscale.Peer{}
