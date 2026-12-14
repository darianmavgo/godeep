package sh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"godeep/kernel/proc"
	"godeep/pkg/gooutside"
)

const goshareUsage = `usage: goshare COMMAND
AirDrop-style local & Tailscale file sharing over GoOutside:
  goshare status                 identity, inbox, Tailscale status, peers, transfers
  goshare peers                  list nearby LAN & Tailscale GoDeep peers
  goshare scan                   probe LAN & refresh Tailscale peers
  goshare ping PEER              verify GoShare QUIC/Tailscale reachability & RTT
  goshare send PEER FILE...      send file(s) to peer name/ID or host:port
  goshare pending                list incoming offers waiting for approval
  goshare accept ID              accept incoming transfer once
  goshare trust ID               accept incoming transfer and trust peer
  goshare decline ID             decline incoming transfer
  goshare trusted                list trusted peers
  goshare untrust ID             remove a peer from trusted devices
  goshare inbox [PATH]           show or set inbox path (e.g. /Volumes/GODEEPDATA/goshare, /Volumes/host/screens)
  goshare name [NAME]            show or set this device's GoShare display name
  goshare tailscale-trust on|off auto-accept verified peers on your own Tailscale account`

func goshareCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.GoShare == nil {
		return errors.New("goshare: service not running (no network)")
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	out := env.out()
	svc := env.GoShare

	switch sub {
	case "status":
		st := svc.Status(ctx)
		fmt.Fprintf(out, "Device:    %s (%s, %s)\n", st.Name, st.ID, st.OS)
		fmt.Fprintf(out, "Listen:    %s (http:%d)\n", st.ListenAddr, st.HTTPPort)
		fmt.Fprintf(out, "Inbox:     %s", st.Inbox)
		if st.InboxHostPath != "" {
			fmt.Fprintf(out, " (%s)", st.InboxHostPath)
		}
		fmt.Fprintln(out)
		if st.TailscaleRunning {
			fmt.Fprintf(out, "Tailscale: %s (%s, auto-trust=%v)\n", st.TailscaleIP, st.TailscaleDNS, st.AutoTrustTailscale)
		} else {
			fmt.Fprintf(out, "Tailscale: offline (auto-trust=%v)\n", st.AutoTrustTailscale)
		}
		fmt.Fprintf(out, "Peers:     %d · Trusted: %d · Pending: %d · Transfers: %d\n",
			len(st.Peers), len(st.Trusted), st.PendingCount, len(st.Transfers))

	case "peers", "scan":
		if sub == "scan" {
			svc.RefreshPeers(ctx)
		}
		st := svc.Status(ctx)
		if len(st.Peers) == 0 {
			fmt.Fprintln(out, "no peers discovered")
			return nil
		}
		w := table(out)
		fmt.Fprintln(w, "ID\tNAME\tOS\tADDR\tTRANSPORT\tTRUSTED\tTAILNET")
		for _, p := range st.Peers {
			tsInfo := "-"
			if p.OnTailnet {
				tsInfo = "tailnet"
				if p.SameUser {
					tsInfo = "same-user"
				}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s:%d\t%s\t%v\t%s\n", p.ID, p.Name, p.OS, p.Addr, p.Port, p.Transport, p.Trusted, tsInfo)
		}
		_ = w.Flush()

	case "send":
		if len(args) < 2 {
			return errors.New("usage: goshare send PEER FILE...")
		}
		target := args[0]
		files := make([]string, 0, len(args)-1)
		for _, f := range args[1:] {
			files = append(files, resolveShellArgPath(env, f))
		}
		tr, err := svc.SendFiles(ctx, target, files)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "sent %d file(s) (%d bytes) to %s via %s\n", len(tr.Files), tr.TotalBytes, tr.PeerName, tr.Transport)

	case "pending":
		st := svc.Status(ctx)
		w := table(out)
		n := 0
		for _, tr := range st.Transfers {
			if tr.State != "pending" {
				continue
			}
			if n == 0 {
				fmt.Fprintln(w, "ID\tFROM\tTRANSPORT\tFILES\tBYTES")
			}
			n++
			var names []string
			for _, f := range tr.Files {
				names = append(names, f.Name)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", tr.ID, tr.PeerName, tr.Transport, strings.Join(names, ","), tr.TotalBytes)
		}
		if n == 0 {
			fmt.Fprintln(out, "no pending offers")
			return nil
		}
		_ = w.Flush()

	case "accept":
		if len(args) != 1 {
			return errors.New("usage: goshare accept TRANSFER_ID")
		}
		return svc.Respond(ctx, args[0], true, false)

	case "trust":
		if len(args) != 1 {
			return errors.New("usage: goshare trust TRANSFER_ID")
		}
		return svc.Respond(ctx, args[0], true, true)

	case "decline":
		if len(args) != 1 {
			return errors.New("usage: goshare decline TRANSFER_ID")
		}
		return svc.Respond(ctx, args[0], false, false)

	case "trusted":
		st := svc.Status(ctx)
		if len(st.Trusted) == 0 {
			fmt.Fprintln(out, "no trusted peers")
			return nil
		}
		w := table(out)
		fmt.Fprintln(w, "ID\tNAME\tADDED")
		for _, tp := range st.Trusted {
			fmt.Fprintf(w, "%s\t%s\t%s\n", tp.ID, tp.Name, tp.AddedAt.Format("2006-01-02 15:04"))
		}
		_ = w.Flush()

	case "untrust":
		if len(args) != 1 {
			return errors.New("usage: goshare untrust PEER_ID")
		}
		return svc.Untrust(ctx, args[0])

	case "inbox":
		if len(args) == 0 {
			fmt.Fprintln(out, svc.Status(ctx).Inbox)
			return nil
		}
		return svc.SetConfig(ctx, "", strings.Join(args, " "), nil)

	case "name":
		if len(args) == 0 {
			fmt.Fprintln(out, svc.Status(ctx).Name)
			return nil
		}
		return svc.SetConfig(ctx, strings.Join(args, " "), "", nil)

	case "tailscale-trust":
		if len(args) != 1 {
			return errors.New("usage: goshare tailscale-trust on|off")
		}
		var on bool
		switch strings.ToLower(args[0]) {
		case "on", "true", "1", "yes":
			on = true
		case "off", "false", "0", "no":
			on = false
		default:
			return fmt.Errorf("goshare tailscale-trust: expected on or off, got %q", args[0])
		}
		return svc.SetConfig(ctx, "", "", &on)

	case "ping":
		jsonOut := false
		var target string
		for _, a := range args {
			if a == "--json" {
				jsonOut = true
				continue
			}
			if target != "" {
				return errors.New("usage: goshare ping [--json] PEER")
			}
			target = a
		}
		if target == "" {
			return errors.New("usage: goshare ping [--json] PEER")
		}
		res := svc.PingPeer(ctx, target)
		if jsonOut {
			enc := json.NewEncoder(out)
			return enc.Encode(res)
		}
		if !res.Reachable {
			return fmt.Errorf("goshare ping %s (%s): %s", res.Peer, res.Addr, res.Error)
		}
		fmt.Fprintf(out, "pong %s (%s) via %s in %.1f ms (os=%s)\n", res.Peer, res.Addr, res.Transport, res.RTTMs, res.OS)

	default:
		return errors.New(goshareUsage)
	}
	return nil
}

func resolveShellArgPath(env Env, arg string) string {
	// Keep Windows drive paths (C:\...) or UNC paths intact for host sends.
	if strings.HasPrefix(arg, `\\`) || (len(arg) >= 3 && arg[1] == ':' && (arg[2] == '\\' || arg[2] == '/')) {
		return arg
	}
	if vol, rel, isRoot, err := resolveShellPath(env, arg); err == nil && !isRoot && vol != "" {
		return vol + ":/" + rel
	}
	return arg
}

var _ = (*gooutside.ShareService)(nil)
