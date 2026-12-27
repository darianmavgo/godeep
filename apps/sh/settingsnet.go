package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// The Settings window's Wi-Fi and Network panes.

func errNeedsDesktop(cmd string) error { return errors.New(cmd + ": requires the desktop") }

type wifiPane struct {
	seen    []brcmfmac.BSS
	scanned bool
	busy    bool
	at      time.Time
	ask     string // the network whose password is being typed
	other   bool   // typing a hidden network's name
	joining string
	focus   bool // put the cursor in the password field
}

// wifiScan looks for networks.
func (a *settingsApp) wifiScan() {
	if a.wifi.busy || a.s.wifi == nil || a.s.wifi.Off || !a.s.wifi.Booted {
		return
	}
	a.wifi.busy, a.wifi.scanned = true, true
	var seen []brcmfmac.BSS
	a.work(func(ctx context.Context) error {
		radio, _, probed, err := findWifi(a.env)
		if err == nil && radio == nil {
			err = errors.New(probed)
		}
		if err != nil {
			return err
		}
		seen, err = radio.Scan(ctx)
		return err
	}, func(err error) {
		a.wifi.busy, a.wifi.at = false, time.Now()
		if err == nil {
			a.wifi.seen = seen
		}
	})
}

// wifiJoin joins a network; a new one is saved once it worked.
func (a *settingsApp) wifiJoin(n brcmfmac.Network, save bool) {
	a.wifi.joining, a.wifi.ask, a.wifi.other = n.SSID, "", false
	a.work(func(ctx context.Context) error {
		if err := joinNetwork(ctx, a.env, n, save); err != nil {
			return err
		}
		_ = applyNet(ctx, a.env)
		return nil
	}, func(err error) {
		a.wifi.joining = ""
		if err != nil && save && n.Passphrase != "" {
			a.wifi.ask, a.wifi.focus = n.SSID, true // another try at the password
			return
		}
		if err == nil {
			a.note = "Joined " + printable(n.SSID)
			delete(a.edits, "wifi-pass")
			delete(a.edits, "wifi-name")
		}
	})
}

func (a *settingsApp) wifiRows() []layout.Widget {
	var rows []layout.Widget
	if a.s.wifi == nil {
		why := a.s.wifiWhy
		if why == "" {
			why = "Looking for the radio…"
		}
		return append(rows, a.row("Wi-Fi", why, nil))
	}
	snap := *a.s.wifi
	if !a.wifi.scanned {
		a.wifiScan()
	}
	state := "Not connected"
	switch {
	case !snap.Booted:
		state = snap.State
	case snap.Off:
		state = "Off"
	case snap.Associated:
		state = "Connected to " + printable(snap.SSID)
		if a.s.addr != "" {
			state += ", " + a.s.addr
		}
	case snap.Joining:
		state = "Joining " + printable(snap.SSID) + "…"
	case snap.Failed != "":
		state += ": " + snap.Failed
	}
	rows = append(rows, a.row("Wi-Fi", state, a.toggle("wifi-on", !snap.Off, func(on bool) {
		a.s.wifi.Off = !on
		a.wifi.scanned = false
		a.work(func(ctx context.Context) error {
			return setRadios(ctx, a.env, func(r *radiosPref) { r.WiFiOff = !on })
		}, nil)
	})))
	if snap.Off || !snap.Booted {
		return rows
	}

	if a.wifi.other {
		rows = append(rows, a.row("Other network", "Its name, and its password unless it's open.", several(
			a.field("wifi-name", "Name", "", 150, 0, nil),
			a.field("wifi-pass", "Password", "", 150, '•', func(string) { a.joinTyped() }),
			a.button("wifi-other-join", "Join", a.joinTyped),
			a.button("wifi-other-no", "Cancel", func() { a.wifi.other = false }))))
	}
	nets := wifiNets(a.wifi.seen, a.s.saved, snap)
	title := "Networks"
	if a.wifi.busy {
		title += " (looking…)"
	}
	rows = append(rows, a.head(title))
	var away []wifiNet
	any := false
	for _, n := range nets {
		if !n.Seen && !n.Current {
			away = append(away, n)
			continue
		}
		any = true
		rows = append(rows, a.wifiRow(n))
	}
	if !any && !a.wifi.busy {
		rows = append(rows, a.text("No networks found."))
	}
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, several(
			a.button("wifi-scan", "Look again", a.wifiScan),
			a.button("wifi-other", "Other network…", func() { a.wifi.other, a.wifi.ask = true, "" })))
	})
	if len(away) > 0 {
		rows = append(rows, a.head("Saved, not in range"))
		for _, n := range away {
			rows = append(rows, a.row(printable(n.SSID), "", a.forget(n.SSID)))
		}
	}
	return append(rows, a.text("A network is saved once it was joined, and joined by itself from then on. Names and passwords are kept in godeep.db."))
}

func (a *settingsApp) joinTyped() {
	name, pass := strings.TrimSpace(a.typed("wifi-name")), a.typed("wifi-pass")
	if name == "" {
		a.note, a.bad = "Type the network's name.", true
		return
	}
	a.wifiJoin(brcmfmac.Network{SSID: name, Passphrase: pass}, true)
}

func (a *settingsApp) forget(ssid string) layout.Widget {
	return a.button("wifi-forget\x00"+ssid, "Forget", func() {
		a.work(func(ctx context.Context) error { return forgetNetwork(ctx, a.env, ssid) }, nil)
	})
}

// bars draws a signal's strength as four bars.
func (a *settingsApp) bars(rssi int8, on bool) layout.Widget {
	n := 1
	for _, over := range []int8{-75, -65, -55} {
		if rssi >= over {
			n++
		}
	}
	return func(gtx layout.Context) layout.Dimensions {
		w, gap, h := gtx.Dp(4), gtx.Dp(2), gtx.Dp(16)
		for i := range 4 {
			c := a.muted()
			switch {
			case i >= n:
				c = panel.Look(a.th).Control
			case on:
				c = style.Good
			}
			x := i * (w + gap)
			paint.FillShape(gtx.Ops, c, gioclip.Rect{Min: image.Pt(x, h-h*(i+1)/4), Max: image.Pt(x+w, h)}.Op())
		}
		return layout.Dimensions{Size: image.Pt(4*w+3*gap, h)}
	}
}

func (a *settingsApp) wifiRow(n wifiNet) layout.Widget {
	row := a.wifiLine(n)
	if !n.Seen {
		return row
	}
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(a.bars(n.RSSI, n.Current)), layout.Rigid(layout.Spacer{Width: 10}.Layout), layout.Flexed(1, row))
	}
}

func (a *settingsApp) wifiLine(n wifiNet) layout.Widget {
	var info []string
	if n.Current {
		info = append(info, "connected")
	}
	if n.Seen {
		info = append(info, fmt.Sprintf("%d dBm", n.RSSI))
		if n.Band != 0 {
			info = append(info, fmt.Sprintf("%d GHz", n.Band))
		}
		info = append(info, n.Security.String())
	}
	if n.Saved {
		info = append(info, "saved")
	}
	sub := strings.Join(info, " · ")
	title := printable(n.SSID)
	id := "\x00" + n.SSID
	switch {
	case n.Current:
		ws := []layout.Widget{a.button("wifi-leave"+id, "Leave", func() {
			a.work(func(ctx context.Context) error {
				radio, _, _, err := findWifi(a.env)
				if err != nil || radio == nil {
					return err
				}
				return radio.Disconnect(ctx)
			}, nil)
		})}
		if n.Saved {
			ws = append(ws, a.forget(n.SSID))
		}
		return a.row(title, sub, several(ws...))
	case a.wifi.joining == n.SSID:
		return a.row(title, "Joining…", nil)
	case a.wifi.ask == n.SSID && n.Security.Passphrase():
		join := func() {
			a.wifiJoin(brcmfmac.Network{SSID: n.SSID, Passphrase: a.typed("wifi-pass")}, true)
		}
		pass := a.field("wifi-pass", "Password", "", 190, '•', func(string) { join() })
		return a.row(title, sub, several(func(gtx layout.Context) layout.Dimensions {
			if a.wifi.focus {
				a.wifi.focus = false
				gtx.Execute(key.FocusCmd{Tag: &a.edits["wifi-pass"].Editor})
			}
			return pass(gtx)
		}, a.button("wifi-join"+id, "Join", join), a.button("wifi-no"+id, "Cancel", func() { a.wifi.ask = "" })))
	case !n.Security.Joinable():
		return a.row(title, sub+" · godeep can't join this kind yet", nil)
	}
	ws := []layout.Widget{a.button("wifi-join"+id, "Join", func() {
		if n.Saved {
			for _, s := range a.s.saved {
				if s.SSID == n.SSID {
					a.wifiJoin(s, false)
					return
				}
			}
		}
		if n.Security.Passphrase() {
			a.wifi.ask, a.wifi.focus, a.wifi.other = n.SSID, true, false
			return
		}
		a.wifiJoin(brcmfmac.Network{SSID: n.SSID}, true)
	})}
	if n.Saved {
		ws = append(ws, a.forget(n.SSID))
	}
	return a.row(title, sub, several(ws...))
}

type netPane struct {
	network  string // the one the fields are about
	manual   bool
	dirty    bool              // manual was chosen here and isn't saved yet
	pingOut  map[string]string // peer ID -> last ping result
	scanning bool
}

func (a *settingsApp) networkRows() []layout.Widget {
	s := &a.s
	if a.net.network != s.network { // another network: its own settings
		a.net = netPane{network: s.network, pingOut: map[string]string{}}
		for _, id := range []string{"net-addr", "net-router", "net-dns"} {
			delete(a.edits, id)
		}
	}
	if a.net.pingOut == nil {
		a.net.pingOut = map[string]string{}
	}
	name := printable(s.network)
	if name == "" || s.network == wired {
		name = "Wired"
	}

	var rows []layout.Widget
	summaryBtns := []layout.Widget{}
	if ip := firstNonEmpty(s.localIP, stripCIDR(s.addr)); ip != "" {
		summaryBtns = append(summaryBtns, a.button("net-copy-ip", "Copy IP", func() {
			_ = copyClipboard(a.ctx, a.env, "", []byte(ip))
			a.note, a.bad = "Copied "+ip, false
		}))
	}
	if s.canRenew && !a.net.manual {
		summaryBtns = append(summaryBtns, a.button("net-renew", "Renew DHCP", func() {
			a.work(func(ctx context.Context) error { return networkRenewCmd(ctx, a.env) }, func(err error) {
				if err == nil {
					a.note = "Requested DHCP renewal"
				}
			})
		}))
	}
	if s.wifi != nil {
		summaryBtns = append(summaryBtns, a.button("net-goto-wifi", "Wi-Fi…", func() { a.selectPane("wi-fi") }))
	}
	summaryBtns = append(summaryBtns, a.button("net-goto-ts", "Tailscale…", func() { a.selectPane("tailscale") }))

	summarySub := fmt.Sprintf("Address %s · router %s · DNS %s\n%s", orDash(s.addr), orDash(s.router), orDash(s.dns), orDash(s.source))
	rows = append(rows, a.row(name, summarySub, several(summaryBtns...)))

	rows = append(rows, a.head("IPv4 & DNS"))
	if s.netWhy != "" {
		rows = append(rows, a.row("IPv4 & DNS", s.netWhy, nil))
	} else {
		if !a.net.dirty {
			a.net.manual = s.net.Mode == "manual"
		}
		save := func(n netPref) {
			network := s.network
			a.work(func(ctx context.Context) error { return saveNet(ctx, a.env, network, n) }, func(err error) {
				if err == nil {
					a.net.dirty = false
					a.note = "Saved for " + name
				}
			})
		}
		collect := func() netPref {
			n := netPref{Mode: "auto", DNS: strings.FieldsFunc(a.typed("net-dns"), func(r rune) bool { return r == ' ' || r == ',' || r == ';' })}
			if a.net.manual {
				n.Mode, n.Address, n.Router = "manual", strings.TrimSpace(a.typed("net-addr")), strings.TrimSpace(a.typed("net-router"))
			}
			return n
		}
		how := 0
		if a.net.manual {
			how = 1
		}
		rows = append(rows, a.row("Address", "Automatic: the network gives one (DHCP).", a.choose("net-mode", []string{"Automatic", "Manual"}, how, func(i int) {
			a.net.manual, a.net.dirty = i == 1, true
			if i == 0 {
				save(collect())
			}
		})))
		submit := func(string) { save(collect()) }
		if a.net.manual {
			addr, router := s.net.Address, s.net.Router
			if addr == "" {
				addr, router = s.addr, s.router
			}
			rows = append(rows,
				a.row("IP address", "With the network's size, like 192.168.1.20/24", a.field("net-addr", "192.168.1.20/24", addr, 190, 0, submit)),
				a.row("Router", "", a.field("net-router", "192.168.1.1", router, 190, 0, submit)))
		}
		rows = append(rows, a.row("DNS servers", "Empty: the network's own. Several: with spaces between.",
			a.field("net-dns", "automatic", strings.Join(s.net.DNS, " "), 190, 0, submit)))
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 4, Bottom: 8}.Layout(gtx, several(a.button("net-save", "Save", func() { save(collect()) })))
		})
		rows = append(rows, a.text("Each Wi-Fi network has its own settings here (net_setup in godeep.db)."))
	}

	if len(s.ifaces) > 0 {
		rows = append(rows, a.head("Local Interfaces"))
		for _, ifc := range s.ifaces {
			var parts []string
			parts = append(parts, ifc.Kind, ifc.State)
			if ifc.Addr != "" {
				parts = append(parts, ifc.Addr)
			}
			if ifc.MAC != "" {
				parts = append(parts, ifc.MAC)
			}
			sub := strings.Join(parts, " · ")
			if ifc.Details != "" && ifc.Details != ifc.Addr {
				sub += "\n" + ifc.Details
			}
			var ctrl layout.Widget
			if ip := stripCIDR(strings.Split(ifc.Addr, ", ")[0]); ip != "" {
				ipCopy := ip
				ctrl = a.button("net-ifc-copy\x00"+ifc.Name, "Copy IP", func() {
					_ = copyClipboard(a.ctx, a.env, "", []byte(ipCopy))
					a.note, a.bad = "Copied "+ipCopy, false
				})
			}
			rows = append(rows, a.row(ifc.Name, sub, ctrl))
		}
	}

	scanTitle := fmt.Sprintf("Local Network Devices (%d)", len(s.lanPeers))
	if a.net.scanning {
		scanTitle += " · scanning…"
	}
	rows = append(rows, a.head(scanTitle))
	if s.hasGoShare {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: 6}.Layout(gtx, a.button("net-scan", "Scan Local Network", func() {
				if a.net.scanning || a.env.GoShare == nil {
					return
				}
				a.net.scanning = true
				a.work(func(ctx context.Context) error {
					a.env.GoShare.RefreshPeers(ctx)
					return nil
				}, func(error) {
					a.net.scanning = false
				})
			}))
		})
	}
	if len(s.lanPeers) == 0 {
		msg := "No GoDeep devices discovered on the local network yet."
		if !s.hasGoShare {
			msg = "GoShare discovery is not running on this board."
		}
		rows = append(rows, a.text(msg))
	} else {
		for _, peer := range s.lanPeers {
			p := peer
			var info []string
			info = append(info, fmt.Sprintf("%s:%d", p.Addr, p.Port))
			if p.OS != "" {
				info = append(info, p.OS)
			}
			if p.Trusted {
				info = append(info, "trusted")
			}
			if out, ok := a.net.pingOut[p.ID]; ok && out != "" {
				info = append(info, out)
			}
			var ctrls []layout.Widget
			if s.hasGoShare {
				ctrls = append(ctrls, a.button("net-ping\x00"+p.ID, "Ping", func() {
					a.net.pingOut[p.ID] = "pinging…"
					var resStr string
					a.work(func(ctx context.Context) error {
						res := a.env.GoShare.PingPeer(ctx, p.ID)
						if !res.Reachable {
							resStr = "unreachable: " + res.Error
							return nil
						}
						resStr = fmt.Sprintf("%.1f ms · %s", res.RTTMs, res.Transport)
						return nil
					}, func(error) {
						a.net.pingOut[p.ID] = resStr
					})
				}))
			}
			addrCopy := p.Addr
			ctrls = append(ctrls, a.button("net-peer-copy\x00"+p.ID, "Copy IP", func() {
				_ = copyClipboard(a.ctx, a.env, "", []byte(addrCopy))
				a.note, a.bad = "Copied "+addrCopy, false
			}))
			rows = append(rows, a.row(printable(p.Name), strings.Join(info, " · "), several(ctrls...)))
		}
	}

	tsSub := "Unavailable on this board."
	if s.tsAvail {
		switch {
		case s.tsState.Running:
			ip := ""
			if len(s.tsState.Status.Self.IPs) > 0 {
				ip = s.tsState.Status.Self.IPs[0].String()
			}
			tsSub = "Connected"
			if ip != "" {
				tsSub += " · " + ip
			}
			if s.tsState.Status.TailnetName != "" {
				tsSub += " · " + s.tsState.Status.TailnetName
			}
		case s.tsState.AuthURL != "":
			tsSub = "Waiting for sign-in"
		case s.tsState.Starting:
			tsSub = "Connecting…"
		default:
			tsSub = "Disconnected"
		}
	}
	rows = append(rows, a.head("Tailscale"))
	rows = append(rows, a.row("Tailscale VPN", tsSub, a.button("net-open-ts", "Manage Tailscale", func() {
		a.selectPane("tailscale")
	})))
	return rows
}
