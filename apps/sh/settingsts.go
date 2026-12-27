package sh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gioui.org/layout"

	"godeep/apps/gomium"
)

type tsPane struct {
	pingOut    map[string]string
	refreshing bool
}

// startTailscaleConnect starts tailscaleConnect without incrementing a.writing
// so the poller keeps updating Frame with Connecting… and the live AuthURL.
func (a *settingsApp) startTailscaleConnect() {
	a.note, a.bad = "Connecting to Tailscale…", false
	if a.env.Tailscale == nil {
		a.note, a.bad = "Tailscale service is unavailable", true
		return
	}
	if a.p == nil {
		return
	}
	a.poke()
	a.p.Go(func(pctx context.Context) {
		err := tailscaleConnect(pctx, a.env, nil)
		a.done <- func() {
			if err != nil {
				a.note, a.bad = err.Error(), true
			} else {
				a.note, a.bad = "Connected to Tailscale", false
			}
		}
		a.poke()
	})
}

func (a *settingsApp) tailscaleRows() []layout.Widget {
	if a.ts.pingOut == nil {
		a.ts.pingOut = map[string]string{}
	}
	s := &a.s
	if !s.tsAvail {
		return []layout.Widget{
			a.row("Tailscale", "Tailscale service is unavailable (no network initialized on this board).", nil),
		}
	}

	ts := s.tsState
	stateSub := "Disconnected"
	switch {
	case ts.Running:
		if ts.Status.TailnetName != "" {
			stateSub = "Connected to " + ts.Status.TailnetName
		} else {
			stateSub = "Connected"
		}
	case ts.AuthURL != "":
		stateSub = "Waiting for browser sign-in"
	case ts.Starting:
		stateSub = "Connecting…"
	case s.tsHasState:
		stateSub = "Disconnected (node credentials saved)"
	}

	var rows []layout.Widget
	rows = append(rows, a.head("Status & Connection"))
	rows = append(rows, a.row("Tailscale", stateSub, a.toggle("ts-on", ts.Running || ts.Starting, func(on bool) {
		if on {
			a.startTailscaleConnect()
			return
		}
		a.work(func(context.Context) error {
			return a.env.Tailscale.Down()
		}, func(err error) {
			if err == nil {
				a.note = "Disconnected from Tailscale"
			}
		})
	})))

	if ts.AuthURL != "" {
		url := ts.AuthURL
		var ctrls []layout.Widget
		if a.env.OpenGio != nil {
			ctrls = append(ctrls, a.button("ts-auth-open", "Open in Browser", func() {
				_ = openGomiumWindow(a.ctx, a.env, url, &gomium.CLIOptions{}, a.env.OpenGio, nil)
			}))
		}
		ctrls = append(ctrls,
			a.button("ts-auth-copy", "Copy URL", func() {
				_ = copyClipboard(a.ctx, a.env, "", []byte(url))
				a.note, a.bad = "Copied sign-in URL", false
			}),
			a.button("ts-auth-cancel", "Cancel", func() {
				a.work(func(context.Context) error { return a.env.Tailscale.Down() }, nil)
			}),
		)
		rows = append(rows, a.row("Sign in to Tailscale", url, several(ctrls...)))
	}

	if ts.LastError != "" && !ts.Running {
		rows = append(rows, a.row("Last error", ts.LastError, nil))
	}

	if ts.Running {
		var ips []string
		for _, ip := range ts.Status.Self.IPs {
			ips = append(ips, ip.String())
		}
		v4 := ""
		if len(ts.Status.Self.IPs) > 0 {
			v4 = ts.Status.Self.IPs[0].String()
		}
		dns := strings.TrimSuffix(ts.Status.Self.DNSName, ".")
		sub := fmt.Sprintf("Hostname %s · IP %s", orDash(ts.Status.Self.HostName), orDash(strings.Join(ips, ", ")))
		if dns != "" {
			sub += "\nMagicDNS: " + dns
		}
		var ctrls []layout.Widget
		if v4 != "" {
			ctrls = append(ctrls, a.button("ts-copy-ip", "Copy IP", func() {
				_ = copyClipboard(a.ctx, a.env, "", []byte(v4))
				a.note, a.bad = "Copied "+v4, false
			}))
		}
		if dns != "" {
			ctrls = append(ctrls, a.button("ts-copy-dns", "Copy DNS", func() {
				_ = copyClipboard(a.ctx, a.env, "", []byte(dns))
				a.note, a.bad = "Copied "+dns, false
			}))
		}
		refreshLabel := "Refresh"
		if a.ts.refreshing {
			refreshLabel = "Refreshing…"
		}
		ctrls = append(ctrls, a.button("ts-refresh", refreshLabel, func() {
			if a.ts.refreshing {
				return
			}
			a.ts.refreshing = true
			a.work(func(ctx context.Context) error {
				rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				_, err := a.env.Tailscale.Status(rctx)
				return err
			}, func(error) {
				a.ts.refreshing = false
			})
		}))
		rows = append(rows, a.row("This Device", sub, several(ctrls...)))

		peers := sortTailscalePeers(ts.Status.Peers)
		online := 0
		for _, p := range peers {
			if p.Online {
				online++
			}
		}
		rows = append(rows, a.head(fmt.Sprintf("Tailnet Devices (%d online / %d)", online, len(peers))))
		if len(peers) == 0 {
			rows = append(rows, a.text("No other devices found on this tailnet."))
		}
		for _, peer := range peers {
			p := peer
			dot := "○ "
			if p.Online {
				dot = "● "
			}
			name := printable(firstNonEmpty(p.HostName, strings.TrimSuffix(p.DNSName, "."), "-"))
			ip := ""
			if len(p.IPs) > 0 {
				ip = p.IPs[0].String()
			}
			var info []string
			info = append(info, orDash(ip))
			if p.OS != "" {
				info = append(info, p.OS)
			}
			if p.SameUser {
				info = append(info, "same-user")
			}
			if !p.Online {
				info = append(info, "offline")
			}
			dnsName := strings.TrimSuffix(p.DNSName, ".")
			if dnsName != "" {
				info = append(info, dnsName)
			}
			key := firstNonEmpty(ip, name)
			if res, ok := a.ts.pingOut[key]; ok && res != "" {
				info = append(info, res)
			}
			var pctrls []layout.Widget
			if ip != "" {
				target := ip
				pctrls = append(pctrls, a.button("ts-ping\x00"+key, "Ping", func() {
					a.ts.pingOut[key] = "pinging…"
					var out string
					a.work(func(ctx context.Context) error {
						rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
						defer cancel()
						res, err := a.env.Tailscale.Ping(rctx, target)
						if err != nil {
							out = err.Error()
							return nil
						}
						mode := "direct"
						if !res.Direct {
							mode = "derp:" + res.DERP
						}
						out = fmt.Sprintf("%s · %s", res.Latency.Round(time.Millisecond), mode)
						return nil
					}, func(error) {
						a.ts.pingOut[key] = out
					})
				}))
				pctrls = append(pctrls, a.button("ts-peer-copy\x00"+key, "Copy IP", func() {
					_ = copyClipboard(a.ctx, a.env, "", []byte(target))
					a.note, a.bad = "Copied "+target, false
				}))
			}
			rows = append(rows, a.row(dot+name, strings.Join(info, " · "), several(pctrls...)))
		}
	}

	rows = append(rows, a.head("Configuration"))
	autoOn := s.tsSaved.Auto == "true" || (s.tsSaved.Auto == "" && (s.tsSaved.AuthKey != "" || s.tsHasState))
	rows = append(rows, a.row("Connect automatically on boot", "Start Tailscale after Wi-Fi connects.", a.toggle("ts-auto", autoOn, func(on bool) {
		val := "false"
		if on {
			val = "true"
		}
		a.work(func(ctx context.Context) error {
			return saveTailscaleConfig(ctx, a.env, tailscaleSavedConfig{Auto: val}, true)
		}, func(err error) {
			if err == nil {
				a.s.tsSaved.Auto = val
				a.note = "Updated auto-connect"
			}
		})
	})))

	if s.hasGoShare {
		rows = append(rows, a.row("Auto-trust own Tailscale devices", "Automatically accept GoShare transfers from your Tailscale account.", a.toggle("ts-autotrust", s.tsAutoTrust, func(on bool) {
			a.work(func(ctx context.Context) error {
				return a.env.GoShare.SetConfig(ctx, "", "", &on)
			}, func(err error) {
				if err == nil {
					a.s.tsAutoTrust = on
					a.note = "Updated GoShare Tailscale trust"
				}
			})
		})))
	}

	collectCfg := func() tailscaleSavedConfig {
		autoVal := s.tsSaved.Auto
		if autoVal == "" && autoOn {
			autoVal = "true"
		}
		return tailscaleSavedConfig{
			Hostname:   strings.TrimSpace(a.typed("ts-hostname")),
			AuthKey:    strings.TrimSpace(a.typed("ts-authkey")),
			ControlURL: strings.TrimSpace(a.typed("ts-control")),
			Tailnet:    strings.TrimSpace(a.typed("ts-tailnet")),
			Auto:       autoVal,
		}
	}
	saveCfg := func(connect bool) {
		cfg := collectCfg()
		a.work(func(ctx context.Context) error {
			return putTailscaleConfig(ctx, a.env, cfg)
		}, func(err error) {
			if err == nil {
				if connect {
					a.startTailscaleConnect()
				} else {
					a.note = "Saved Tailscale configuration"
				}
			}
		})
	}
	submitSave := func(string) { saveCfg(false) }
	rows = append(rows,
		a.row("Hostname", "Device name on your tailnet.", a.field("ts-hostname", defaultTailscaleHostname(), s.tsSaved.Hostname, 210, 0, submitSave)),
		a.row("Auth key", "Optional tskey-auth-… for unattended login.", a.field("ts-authkey", "optional", s.tsSaved.AuthKey, 210, '•', submitSave)),
		a.row("Control URL", "Optional custom control server (e.g. Headscale).", a.field("ts-control", "https://controlplane.tailscale.com", s.tsSaved.ControlURL, 210, 0, submitSave)),
		a.row("Expected tailnet", "Optional tailnet name verified by selftest.", a.field("ts-tailnet", "optional", s.tsSaved.Tailnet, 210, 0, submitSave)),
	)
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 4, Bottom: 8}.Layout(gtx, several(
			a.button("ts-save", "Save", func() { saveCfg(false) }),
			a.button("ts-save-connect", "Save & Connect", func() { saveCfg(true) }),
			a.button("ts-logout", "Reset Node State", func() {
				a.work(func(context.Context) error {
					return a.env.Tailscale.Logout()
				}, func(err error) {
					if err == nil {
						a.note = "Cleared saved Tailscale node state"
					}
				})
			}),
		))
	})
	rows = append(rows, a.text("Settings are stored in godeep.db (tailscale_config). Node credentials are stored in GODEEPDATA:/tailscale/."))
	return rows
}
