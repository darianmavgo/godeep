package sh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"godeep/net/tailscale"
	"godeep/pkg/gooutside"
)

type netFacts struct {
	Name     string
	Up       bool
	Addr     string
	IP       string
	Router   string
	DNS      string
	Source   string
	CanRenew bool
	LANPeers []gooutside.PeerRecord
}

type tsFacts struct {
	Running   bool
	Starting  bool
	AuthURL   string
	LastError string
	Tailnet   string
	SelfName  string
	SelfIP    string
	SelfDNS   string
	Peers     []tailscale.Peer
}

func tsLabel(t tsFacts) string {
	switch {
	case t.Running:
		return "TS"
	case t.AuthURL != "":
		return "TS login"
	case t.Starting:
		return "TS…"
	default:
		return "TS off"
	}
}

func tsAlert(t tsFacts) bool {
	return !t.Running && t.AuthURL != ""
}

func netPillLabel(n netFacts) string {
	if !n.Up {
		return "LAN off"
	}
	if n.IP != "" {
		return clipLabel("LAN " + n.IP)
	}
	return "LAN"
}

// tsMenu builds the Tailscale menu bar dropdown lines and actions.
func tsMenu(t tsFacts) (lines, acts []string) {
	add := func(line, act string) { lines, acts = append(lines, line), append(acts, act) }
	switch {
	case t.Running:
		add("Tailscale\tRunning", "")
		if t.Tailnet != "" {
			add("Tailnet\t"+t.Tailnet, "")
		}
		if t.SelfIP != "" {
			self := t.SelfIP
			if t.SelfName != "" {
				self = t.SelfName + " · " + t.SelfIP
			}
			add("This device\t"+self, "copy:"+t.SelfIP)
		}
		if t.SelfDNS != "" {
			dns := strings.TrimSuffix(t.SelfDNS, ".")
			add("MagicDNS\t"+dns, "copy:"+dns)
		}
		add("", "")
		add("Disconnect Tailscale", "ts-down")
		add("Refresh Tailscale", "ts-refresh")
		peers := sortTailscalePeers(t.Peers)
		if len(peers) > 0 {
			add("", "")
			online := 0
			for _, p := range peers {
				if p.Online {
					online++
				}
			}
			add(fmt.Sprintf("Devices (%d online / %d)", online, len(peers)), "")
			const maxMenuPeers = 8
			for i, p := range peers {
				if i >= maxMenuPeers {
					add(fmt.Sprintf("  +%d more in Tailscale Settings…", len(peers)-maxMenuPeers), "settings:tailscale")
					break
				}
				name := printable(firstNonEmpty(p.HostName, strings.TrimSuffix(p.DNSName, "."), "-"))
				if p.Online && len(p.IPs) > 0 {
					ip := p.IPs[0].String()
					info := ip
					if p.OS != "" {
						info += " · " + p.OS
					}
					add("▸ "+name+"\t"+info, "copy:"+ip)
				} else {
					add("  "+name+"\toffline", "")
				}
			}
		}
	case t.AuthURL != "":
		add("Tailscale\tNeeds sign-in", "")
		add("Open Sign-In in Browser", "auth:"+t.AuthURL)
		add("Copy Sign-In URL", "copy:"+t.AuthURL)
		add("Cancel Sign-In", "ts-down")
	case t.Starting:
		add("Tailscale\tConnecting…", "")
		add("Cancel Connection", "ts-down")
	default:
		add("Tailscale\tOff", "")
		add("Connect Tailscale", "ts-up")
	}
	if t.LastError != "" && !t.Running {
		add("Error\t"+clipLabel(t.LastError), "")
	}
	add("", "")
	add("Tailscale Settings…", "settings:tailscale")
	add("Network Settings…", "settings:network")
	return
}

// netMenu builds the Local Network menu bar dropdown lines and actions.
func netMenu(n netFacts) (lines, acts []string) {
	add := func(line, act string) { lines, acts = append(lines, line), append(acts, act) }
	name := orDash(printable(n.Name))
	if !n.Up {
		add("Local Network\t"+name+" (offline)", "")
	} else {
		add("Local Network\t"+name, "")
	}
	if n.Addr != "" {
		copyVal := n.IP
		if copyVal == "" {
			copyVal = stripCIDR(n.Addr)
		}
		add("IP Address\t"+n.Addr, "copy:"+copyVal)
	}
	if n.Router != "" {
		add("Router\t"+n.Router, "copy:"+n.Router)
	}
	if n.DNS != "" {
		add("DNS\t"+n.DNS, "")
	}
	if n.Source != "" {
		add("Source\t"+n.Source, "")
	}
	if len(n.LANPeers) > 0 {
		add("", "")
		add(fmt.Sprintf("Local Devices (%d)", len(n.LANPeers)), "")
		const maxPeers = 6
		for i, p := range n.LANPeers {
			if i >= maxPeers {
				add(fmt.Sprintf("  +%d more in Network Settings…", len(n.LANPeers)-maxPeers), "settings:network")
				break
			}
			info := p.Addr
			if p.OS != "" {
				info += " · " + p.OS
			}
			add("▸ "+printable(p.Name)+"\t"+info, "copy:"+p.Addr)
		}
	}
	add("", "")
	if n.CanRenew {
		add("Renew DHCP", "net-renew")
	}
	add("Scan Local Network", "net-scan")
	add("Network Settings…", "settings:network")
	add("Tailscale Settings…", "settings:tailscale")
	return
}

// netMenuClick handles clicks on the Tailscale or Local Network tray menus.
func (dk *desktop) netMenuClick(ctx context.Context, lines, acts []string, i int) (close bool) {
	if i < 0 || i >= len(acts) || i >= len(lines) {
		return false
	}
	env := dk.env
	act, arg, _ := strings.Cut(acts[i], ":")
	do := func(app, title string, f func(context.Context) error) {
		dk.parent.Go(func(pctx context.Context) {
			if err := f(pctx); err != nil && pctx.Err() == nil {
				_ = notify(pctx, env, app, title, err.Error(), "")
			}
			dk.house.now()
		})
	}
	switch act {
	case "":
		return false
	case "copy":
		if arg != "" {
			_ = copyClipboard(ctx, env, "", []byte(arg))
			dk.house.banner("Copied", arg)
		}
	case "auth":
		if arg != "" {
			dk.openGomium(ctx, arg)
		}
	case "settings":
		dk.openSettings(arg, "")
	case "ts-up":
		do("Tailscale", "Couldn't connect", func(pctx context.Context) error {
			return tailscaleConnect(pctx, env, nil)
		})
		return true
	case "ts-down":
		do("Tailscale", "Couldn't disconnect", func(context.Context) error {
			if env.Tailscale == nil {
				return nil
			}
			return env.Tailscale.Down()
		})
		return false
	case "ts-refresh":
		do("Tailscale", "Couldn't refresh", func(pctx context.Context) error {
			if env.Tailscale == nil || !env.Tailscale.Running() {
				return nil
			}
			rctx, cancel := context.WithTimeout(pctx, 5*time.Second)
			defer cancel()
			_, err := env.Tailscale.Status(rctx)
			return err
		})
		return false
	case "net-renew":
		do("Network", "Couldn't renew DHCP", func(pctx context.Context) error {
			return networkRenewCmd(pctx, env)
		})
		return false
	case "net-scan":
		do("Network", "Couldn't scan local network", func(pctx context.Context) error {
			if env.GoShare != nil {
				env.GoShare.RefreshPeers(pctx)
			}
			return nil
		})
		return false
	}
	return true
}
