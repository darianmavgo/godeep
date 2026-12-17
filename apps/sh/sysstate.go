package sh

import (
	"context"
	"strings"
	"time"

	"godeep/drivers/broadcom/brcmfmac"
)

// sysState is everything the Settings window shows, read in one go.
type sysState struct {
	wifi    *brcmfmac.WiFiSnap // nil: no radio
	wifiWhy string
	saved   []brcmfmac.Network

	network           string // netName
	net               netPref
	netWhy            string // why there's nothing to set
	addr, router, dns string
	source            string

	keys  keyboardPref
	ptr   pointerPref
	clock clockPref
	now   time.Time
}

func readSys(ctx context.Context, env Env) sysState {
	var s sysState
	if radio, _, probed, err := findWifi(env); err != nil {
		s.wifiWhy = err.Error()
	} else if radio == nil {
		s.wifiWhy = probed
	} else {
		snap := radio.Snapshot()
		s.wifi = &snap
	}
	s.saved, _ = loadNetworks(ctx, env)
	s.keys, s.ptr = defKeyboard, defPointer
	if st, err := godeepDB(ctx, env); err == nil {
		s.keys, s.ptr = inputPrefs(ctx, st)
		s.clock = readClock(ctx, st)
	}
	s.now = deskNow(env)
	s.network = netName(env)
	s.net, _ = netPrefFor(ctx, env, s.network)
	if n, err := netStack(ctx, env); err != nil {
		s.netWhy = strings.TrimSpace(err.Error())
	} else {
		c := n.Config()
		if c.Addr.IsValid() {
			s.addr = c.Addr.String()
		}
		if c.Gateway.IsValid() {
			s.router = c.Gateway.String()
		}
		s.dns, s.source = joinAddrs(c.DNS), n.Source()
	}
	return s
}
