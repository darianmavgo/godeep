package sh

import (
	"context"
	"image"
	"time"

	"godeep/apps/deskmode"
	"godeep/drivers/apple/smc"
	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/gpu"
	"godeep/kernel/wm"
	"godeep/net/bluetooth"
	"godeep/net/tailscale"
	"godeep/pkg/gooutside"
	"godeep/pkg/settings"
)

// sysState is everything the Settings window shows, read in one go.
type sysState struct {
	wifi    *brcmfmac.WiFiSnap // nil: no radio
	wifiWhy string
	saved   []brcmfmac.Network

	bt    *bluetooth.HostSnap // nil: no controller
	btWhy string

	network           string // netName
	net               netPref
	netWhy            string // why there's nothing to set
	addr, router, dns string
	source            string
	localIP           string
	canRenew          bool
	ifaces            []localIface
	lanPeers          []gooutside.PeerRecord

	tsAvail     bool
	tsState     tailscale.ServiceState
	tsSaved     tailscaleSavedConfig
	tsHasState  bool
	tsAutoTrust bool
	hasGoShare  bool

	keys  keyboardPref
	ptr   pointerPref
	clock clockPref
	now   time.Time

	disp   displaysPref
	panel  image.Point
	nits   int
	dims   bool // the panel has a brightness
	port   bool // there is a port for a second monitor
	mon    image.Point
	shows  string // what the monitor shows: extended, mirrored or "" (monitorShowing)
	modes  []gpu.Mode
	energy energyPref
	bat    *smc.Battery
	speeds bool // the processors have power modes
	mic    micPref
	mics   []string
	play   playSnap
	night    nightPref
	mode     string          // the desktop's
	organs   []deskmode.Mode // the modes there are
	dock     dockPref
	hot      wm.HotCorners
	style    string
	styles   []string
	appear   appearancePref
	swatches []styleSwatch
	walls    []wallOption
	zoom     zoomPref
	talk     narratorPref
}

func readBattery(ctx context.Context, env Env) *smc.Battery {
	if b, ok := find[batteryReader](env); ok {
		if v, err := b.Battery(ctx); err == nil {
			return &v
		}
	}
	return nil
}

// deskChoices is godeep.db with everything the Settings window shows of it
// read at once: one by one that took 3 s on the Mac.
func deskChoices(ctx context.Context, env Env) (*settings.Store, error) {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return nil, err
	}
	return st.Read(ctx, settings.DesktopPrefs, settings.ClockConfig, settings.DesktopStyle, settings.DesktopStyles, settings.DesktopModes)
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
	s.disp, s.energy, s.mic, s.night, s.zoom, s.talk = defDisplays, defEnergy, defMic, defNight, defZoom, defNarrator
	s.dock = defDock
	s.appear = defAppearance
	names := func(ctx context.Context) []string { return styleNames(ctx, env) }
	if st, err := deskChoices(ctx, env); err == nil {
		names = func(ctx context.Context) []string { return styleNamesIn(ctx, st) }
		s.keys, s.ptr = inputPrefs(ctx, st)
		s.clock = readClock(ctx, st)
		s.disp = deskPref(ctx, st, "displays", defDisplays)
		s.mode, s.style = deskmode.Current(ctx, st), styleInUse(ctx, st)
		s.dock = deskPref(ctx, st, "dock", defDock).normalized()
		s.hot = deskPref(ctx, st, "hotcorners", defHotCorners)
		s.appear = deskPref(ctx, st, "appearance", defAppearance)
		if s.appear.check() != nil {
			s.appear = defAppearance
		}
		s.swatches = readStyleSwatches(ctx, st)
		s.walls = readWallOptions(ctx, st)
		s.organs, _ = deskmode.List(ctx, st)
		s.energy = deskPref(ctx, st, "energy", defEnergy)
		s.mic = deskPref(ctx, st, "mic", defMic)
		s.night = deskPref(ctx, st, "night", defNight)
		s.zoom = deskPref(ctx, st, "zoom", defZoom)
		s.talk = deskPref(ctx, st, "narrator", defNarrator)
	} else {
		s.swatches = readStyleSwatches(ctx, nil)
		s.walls = readWallOptions(ctx, nil)
	}
	s.styles = names(ctx)
	s.now = deskNow(env)
	s.play = session.snap()
	s.mics = micNames(env)
	_, s.speeds = find[cpuModes](env)
	if b, ok := find[backlight](env); ok {
		s.nits = b.Brightness()
		s.dims = s.nits > 0
	}
	if g, _, err := findDisplay(env); err == nil {
		s.panel = g.Size()
	}
	if m, _ := findMonitor(env); m != nil {
		s.port = true
		if g := m.Monitor(); g != nil {
			s.mon = g.Size()
			s.shows = showingOn(m)
			if p, ok := m.(gpu.ModeSetter); ok {
				s.modes = p.Modes()
			}
		}
	}
	s.network = netName(env)
	s.net, _ = netPrefFor(ctx, env, s.network)
	ln := readLocalNetwork(ctx, env, true)
	s.ifaces = ln.Interfaces
	s.lanPeers = ln.LANPeers
	s.canRenew = ln.CanRenew
	s.localIP = ln.IP
	s.addr, s.router, s.dns, s.source, s.netWhy = ln.Addr, ln.Router, ln.DNS, ln.Source, ln.NetWhy
	if env.Tailscale != nil {
		s.tsAvail = true
		s.tsState = env.Tailscale.Snapshot()
		s.tsSaved, _ = loadTailscaleConfig(ctx, env)
		s.tsHasState = env.Tailscale.HasSavedState()
	}
	if env.GoShare != nil {
		s.hasGoShare = true
		pctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		s.tsAutoTrust = env.GoShare.Status(pctx).AutoTrustTailscale
		cancel()
	}
	return s
}
