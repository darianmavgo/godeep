package sh

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/cap"
	"godeep/kernel/proc"
	"godeep/net/bluetooth"
	"godeep/net/netstack"
	"godeep/pkg/settings"
)

// What the Wi-Fi and Bluetooth menus, the Settings window and the commands
// share: turning the radios on and off, the list of networks, joining, and
// each network's address and name servers (net.setup in godeep.db).

// radiosPref is what the person turned off; both are on until then.
type radiosPref struct {
	WiFiOff      bool `json:"wifi_off"`
	BluetoothOff bool `json:"bluetooth_off"`
}

// wifiNet is a network as people see it: one line for all its access
// points.
type wifiNet struct {
	SSID     string
	RSSI     int8
	Band     uint8
	Channel  uint8
	Security brcmfmac.Security
	Seen     bool // in range at the last scan
	Saved    bool
	Current  bool
}

// wifiNets puts together the last scan, the saved networks and the one
// that is joined: that one first, then those in range, saved ones before
// strangers, the strongest first.
func wifiNets(seen []brcmfmac.BSS, saved []brcmfmac.Network, snap brcmfmac.WiFiSnap) []wifiNet {
	by := map[string]*wifiNet{}
	get := func(ssid string) *wifiNet {
		n := by[ssid]
		if n == nil {
			n = &wifiNet{SSID: ssid}
			by[ssid] = n
		}
		return n
	}
	for _, b := range seen {
		if strings.Trim(b.SSID, "\x00") == "" {
			continue // hidden: it has to be typed
		}
		n := get(b.SSID)
		if !n.Seen || b.RSSI > n.RSSI {
			n.RSSI, n.Band, n.Channel, n.Security, n.Seen = b.RSSI, b.Band, b.Channel, b.Security, true
		}
	}
	for _, s := range saved {
		n := get(s.SSID)
		n.Saved = true
		if !n.Seen && s.Passphrase != "" {
			n.Security = brcmfmac.WPA2PSK
		}
	}
	if snap.Associated && snap.SSID != "" {
		get(snap.SSID).Current = true
	}
	out := make([]wifiNet, 0, len(by))
	for _, n := range by {
		out = append(out, *n)
	}
	rank := func(n wifiNet) int {
		switch {
		case n.Current:
			return 0
		case n.Seen && n.Saved:
			return 1
		case n.Seen:
			return 2
		}
		return 3
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if a.Seen && a.RSSI != b.RSSI {
			return a.RSSI > b.RSSI
		}
		return a.SSID < b.SSID
	})
	return out
}

// printable is an SSID as text: it can hold any bytes.
func printable(s string) string {
	s = strings.ToValidUTF8(s, "?")
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, s)
}

// joinWait is how long a join may take, password check included.
const joinWait = 25 * time.Second

// joinNetwork joins n and waits until it worked; the error says why not.
// A network that worked is saved when save is set, so it is joined by
// itself from then on.
func joinNetwork(ctx context.Context, env Env, n brcmfmac.Network, save bool) error {
	if _, err := brcmfmac.EncodeNetworks([]brcmfmac.Network{n}); err != nil { // validates
		return err
	}
	radio, _, probed, err := findWifi(env)
	if err == nil && radio == nil {
		err = errors.New(probed)
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, joinWait)
	defer cancel()
	if err := radio.Connect(ctx, n.SSID, n.Passphrase); err != nil {
		return err
	}
	var failed string
	if !pollUntil(ctx, func() bool {
		s := radio.Snapshot()
		failed = s.Failed
		return failed != "" || s.Associated && s.SSID == n.SSID
	}) {
		failed = "no answer (out of range?)"
	}
	if failed != "" {
		_ = radio.GiveUp(context.WithoutCancel(ctx)) // stop the driver's own retries
		return fmt.Errorf("couldn't join %s: %s", printable(n.SSID), failed)
	}
	if save {
		if err := saveNetwork(ctx, env, n); err != nil {
			return fmt.Errorf("joined %s, but couldn't save it: %w", printable(n.SSID), err)
		}
	}
	return nil
}

// forgetNetwork removes a saved network, and leaves it if it's joined.
func forgetNetwork(ctx context.Context, env Env, ssid string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if err := st.Delete(ctx, settings.WiFiNetworks, ssid); err != nil {
		return err
	}
	if radio, _, _, err := findWifi(env); err == nil && radio != nil {
		if s := radio.Snapshot(); s.SSID == ssid && (s.Associated || s.Joining) {
			return radio.Disconnect(ctx)
		}
	}
	return nil
}

// setRadios stores which radios are on and switches them.
func setRadios(ctx context.Context, env Env, change func(*radiosPref)) error {
	r, err := changePref(ctx, env, "radios", radiosPref{}, func(r *radiosPref) error { change(r); return nil })
	if err != nil {
		return err
	}
	return applyRadios(ctx, env, r)
}

type powered interface {
	SetPower(ctx context.Context, on bool) error
}

// applyRadios makes the radios be as r says. A radio that isn't there yet
// is no error: the keeper applies it once it is.
func applyRadios(ctx context.Context, env Env, r radiosPref) error {
	if env.Dev == nil {
		return nil
	}
	var first error
	set := func(p powered, on bool) {
		if err := p.SetPower(ctx, on); err != nil && first == nil {
			first = err
		}
	}
	if radio, _, _, err := findWifi(env); err == nil && radio != nil {
		set(radio, !r.WiFiOff)
	}
	for _, s := range env.Dev.List() {
		if b, ok := s.Service.(btSnapper); ok && b.Snapshot().State == "ready" {
			if p, ok := s.Service.(powered); ok {
				set(p, !r.BluetoothOff)
			}
		}
	}
	return first
}

// netPref is one network's row in net.setup.
type netPref struct {
	Mode    string   `json:"mode"`              // auto, manual
	Address string   `json:"address,omitempty"` // 192.168.1.20/24
	Router  string   `json:"router,omitempty"`
	DNS     []string `json:"dns,omitempty"`
}

// wired is the name in net.setup for every network that has none.
const wired = "wired"

// setup reads the row.
func (n netPref) setup() (netstack.Setup, error) {
	var s netstack.Setup
	var err error
	if n.Mode == "manual" {
		a := strings.TrimSpace(n.Address)
		if !strings.Contains(a, "/") {
			a += "/24"
		}
		if s.Addr, err = netip.ParsePrefix(a); err != nil {
			return s, fmt.Errorf("%q isn't an address like 192.168.1.20/24", n.Address)
		}
		if r := strings.TrimSpace(n.Router); r != "" {
			if s.Gateway, err = netip.ParseAddr(r); err != nil {
				return s, fmt.Errorf("%q isn't a router's address like 192.168.1.1", n.Router)
			}
		}
	}
	for _, d := range n.DNS {
		a, err := netip.ParseAddr(strings.TrimSpace(d))
		if err != nil {
			return s, fmt.Errorf("%q isn't a DNS server's address like 1.1.1.1", d)
		}
		s.DNS = append(s.DNS, a)
	}
	return s, s.Check()
}

func (n netPref) String() string {
	s := "automatic (DHCP)"
	if n.Mode == "manual" {
		s = n.Address
		if n.Router != "" {
			s += ", router " + n.Router
		}
	}
	if len(n.DNS) > 0 {
		s += ", DNS " + strings.Join(n.DNS, " ")
	}
	return s
}

// setStack is the network stack's own part (net/netstack.Stack). A program
// on another system has that system's network instead.
type setStack interface {
	SetUp(netstack.Setup) error
	Config() netstack.Config
	Source() string
}

func netStack(ctx context.Context, env Env) (setStack, error) {
	return netStackWithin(ctx, env, 2*time.Second)
}

// netStackNow is netStack for showing it: a stack that isn't up yet (until
// Wi-Fi joins, some 50 s into a Mac's boot) is said so at once, so Settings
// doesn't wait for it.
func netStackNow(ctx context.Context, env Env) (setStack, error) {
	return netStackWithin(ctx, env, 20*time.Millisecond)
}

func netStackWithin(ctx context.Context, env Env, d time.Duration) (setStack, error) {
	if env.Net == nil {
		return nil, errors.New("no network")
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	n, err := cap.Underlying(ctx, env.Net)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
		return nil, errors.New("the network is still starting")
	}
	if err != nil {
		return nil, err
	}
	s, ok := n.(setStack)
	if !ok {
		return nil, errors.New("this system's own settings hold its network addresses")
	}
	return s, nil
}

// netName is the name in net.setup of the network in use.
func netName(env Env) string {
	if radio, _, _, err := findWifi(env); err == nil && radio != nil {
		if s := radio.Snapshot(); s.Associated && s.SSID != "" {
			return s.SSID
		}
	}
	return wired
}

func netPrefFor(ctx context.Context, env Env, network string) (netPref, error) {
	n := netPref{Mode: "auto"}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return n, err
	}
	_, err = st.Get(ctx, settings.NetSetup, network, &n)
	return n, err
}

// applyNet sets the stack up as net.setup says for the network in use.
func applyNet(ctx context.Context, env Env) error {
	s, err := netStack(ctx, env)
	if err != nil {
		return err
	}
	n, err := netPrefFor(ctx, env, netName(env))
	if err != nil {
		return err
	}
	up, err := n.setup()
	if err != nil {
		return err
	}
	return s.SetUp(up)
}

// saveNet checks and stores a network's row and applies it if that network
// is in use.
func saveNet(ctx context.Context, env Env, network string, n netPref) error {
	if _, err := n.setup(); err != nil {
		return err
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if n.Mode != "manual" && len(n.DNS) == 0 {
		err = st.Delete(ctx, settings.NetSetup, network)
	} else {
		err = st.Put(ctx, settings.NetSetup, network, n)
	}
	if err != nil || netName(env) != network {
		return err
	}
	return applyNet(ctx, env)
}

const netsetUsage = `usage: netset                              the network in use, its address and name servers
       netset auto                         address and name servers from the network (DHCP)
       netset dns [ADDRESS...]             other name servers; none: the network's own
       netset manual ADDRESS/BITS [ROUTER] a fixed address (192.168.1.20/24 192.168.1.1)
Each Wi-Fi network has its own setting, kept in godeep.db (net_setup).`

func init() {
	builtins["netset"] = builtin{"netset [auto | dns [ADDRESS...] | manual ADDRESS/BITS [ROUTER]]: the address and name servers on this network, kept for each Wi-Fi network", netsetCmd}
}

func netsetCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	network := netName(env)
	n, err := netPrefFor(ctx, env, network)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		switch {
		case args[0] == "auto" && len(args) == 1:
			n = netPref{Mode: "auto"}
		case args[0] == "dns":
			n.DNS = args[1:]
		case args[0] == "manual" && (len(args) == 2 || len(args) == 3):
			n.Mode, n.Address, n.Router = "manual", args[1], ""
			if len(args) == 3 {
				n.Router = args[2]
			}
		default:
			return errors.New(netsetUsage)
		}
		if err := saveNet(ctx, env, network, n); err != nil {
			return err
		}
	}
	fmt.Fprintf(env.out(), "%s: %s\n", printable(network), n)
	if s, err := netStack(ctx, env); err == nil {
		c := s.Config()
		fmt.Fprintf(env.out(), "now %s, router %s, DNS %s (%s)\n", c.Addr, c.Gateway, joinAddrs(c.DNS), s.Source())
	}
	return nil
}

func joinAddrs(as []netip.Addr) string {
	if len(as) == 0 {
		return "none"
	}
	var out []string
	for _, a := range as {
		out = append(out, a.String())
	}
	return strings.Join(out, " ")
}

// wifiState is what the Wi-Fi menu shows of the keeper's work.
type wifiState struct {
	seen  []brcmfmac.BSS
	saved []brcmfmac.Network
	at    time.Time // of the scan; zero: none yet
	busy      bool      // scanning
	err       string
	localAddr string // optional local IPv4/CIDR shown in the Wi-Fi menu
}

// wifiKeeper is the desktop's goroutine for the radios: it scans when the
// menu opens, joins a saved network when there is none (unless the person
// left it), and applies net.setup and what was turned off.
type wifiKeeper struct {
	dk    *desktop
	scan  chan struct{}
	state atomic.Pointer[wifiState]
}

func newWifiKeeper(dk *desktop) *wifiKeeper {
	k := &wifiKeeper{dk: dk, scan: make(chan struct{}, 1)}
	k.state.Store(&wifiState{})
	return k
}

// look asks for a fresh list of networks.
func (k *wifiKeeper) look() {
	select {
	case k.scan <- struct{}{}:
	default:
	}
}

const (
	bootWait   = 45 * time.Second // the startup service `wifi auto` has the radio first
	rejoinGap  = 30 * time.Second
	rejoinMost = 5 * time.Minute
)

func (k *wifiKeeper) run(ctx context.Context) {
	env := k.dk.env
	start := time.Now()
	next := start.Add(bootWait)
	var tok settings.ChangeToken
	var was string
	first := true
	gap := rejoinGap / 2 // doubles while nothing can be joined
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-k.scan:
			k.rescan(ctx)
			continue
		case <-t.C:
		}
		st, err := godeepDB(ctx, env)
		if err != nil {
			continue
		}
		radio, _, _, _ := findWifi(env)
		var snap brcmfmac.WiFiSnap
		if radio != nil {
			snap = radio.Snapshot()
		}
		now := fmt.Sprint(radio != nil, snap.Associated, snap.SSID)
		if c := st.ChangeToken(); first || c != tok || now != was {
			if now != was || c != tok {
				gap = rejoinGap / 2
			}
			tok, was, first = c, now, false
			_ = applyRadios(ctx, env, deskPref(ctx, st, "radios", radiosPref{}))
			_ = applyNet(ctx, env)
			if saved, err := loadNetworks(ctx, env); err == nil {
				s := *k.state.Load()
				s.saved = saved
				k.state.Store(&s)
			}
		}
		if radio == nil || snap.Associated || snap.Joining || snap.Off || snap.Left || time.Now().Before(next) {
			continue
		}
		if gap = min(2*gap, rejoinMost); k.rejoin(ctx) {
			gap = rejoinGap
		}
		next = time.Now().Add(gap)
	}
}

// rejoin joins the strongest saved network in range and reports whether it
// did.
func (k *wifiKeeper) rejoin(ctx context.Context) bool {
	saved := k.state.Load().saved
	if len(saved) == 0 {
		return false
	}
	k.rescan(ctx)
	n, ok := brcmfmac.PickNetwork(saved, k.state.Load().seen)
	if !ok {
		return false
	}
	err := joinNetwork(ctx, k.dk.env, n, false)
	if err != nil && ctx.Err() == nil && k.dk.env.Log != nil {
		fmt.Fprintf(recorder{k.dk.env.Log}, "wifi: %v\n", err)
	}
	return err == nil
}

func (k *wifiKeeper) rescan(ctx context.Context) {
	radio, _, _, err := findWifi(k.dk.env)
	if err != nil || radio == nil {
		return
	}
	s := *k.state.Load()
	s.busy = true
	b := s
	k.state.Store(&b)
	seen, err := radio.Scan(ctx)
	s.busy, s.err = false, ""
	if err != nil {
		s.err = err.Error()
	} else {
		s.seen, s.at = seen, time.Now()
	}
	k.state.Store(&s)
}

// signalBars draws a signal strength.
func signalBars(rssi int8) string { return btSignalBars(rssi) }

// wifiMenuMax is how many networks the menu lists; the Settings window has
// them all.
const wifiMenuMax = 12

// wifiMenu is the Wi-Fi menu and what a click on each line does ("": the
// line is a label): join:SSID, ask:SSID (it needs a password), leave, on,
// off, scan, settings.
func wifiMenu(snap brcmfmac.WiFiSnap, s wifiState) (lines, acts []string) {
	add := func(line, act string) { lines, acts = append(lines, line), append(acts, act) }
	if !snap.Booted {
		add("Wi-Fi\t"+orDash(snap.State), "")
		add("Wi-Fi Settings…", "settings")
		return
	}
	if snap.Off {
		add("Wi-Fi\toff", "")
		add("Turn Wi-Fi on", "on")
		add("Wi-Fi Settings…", "settings")
		return
	}
	switch {
	case snap.Joining:
		add("Joining "+printable(snap.SSID)+"…", "")
	case snap.Associated:
	case snap.Failed != "":
		add("Not connected\t"+snap.Failed, "")
	default:
		add("Not connected", "")
	}
	n, shown := 0, false
	for _, w := range wifiNets(s.seen, s.saved, snap) {
		if !w.Seen && !w.Current || n >= wifiMenuMax {
			continue
		}
		n++
		info := ""
		if w.Seen {
			info = signalBars(w.RSSI) + " " + w.Security.String()
		}
		switch {
		case w.Current:
			add("▸ "+printable(w.SSID)+"\t"+strings.TrimSpace(info), "")
			add("Leave "+printable(w.SSID), "leave")
			if s.localAddr != "" {
				add("Local IP\t"+s.localAddr, "copy:"+stripCIDR(s.localAddr))
			}
			continue
		case !shown:
			shown = true
			add("", "")
			add("Networks", "")
		}
		act := "ask:" + w.SSID
		switch {
		case w.Saved:
			info += " saved"
			act = "join:" + w.SSID
		case w.Security == brcmfmac.Open:
			act = "join:" + w.SSID
		case !w.Security.Joinable():
			act = ""
			info += " (not supported)"
		}
		add("  "+printable(w.SSID)+"\t"+info, act)
	}
	add("", "")
	switch {
	case s.busy:
		add("Looking for networks…", "")
	case s.err != "":
		add("Look again\t"+s.err, "scan")
	default:
		add("Look again", "scan")
	}
	add("Turn Wi-Fi off", "off")
	if s.localAddr != "" {
		add("Network Settings…", "netsettings")
	}
	add("Wi-Fi Settings…", "settings")
	return
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// btMenu is the Bluetooth menu: connect:ADDR, disconnect:ADDR, on, off,
// settings.
func btMenu(b btFacts) (lines, acts []string) {
	add := func(line, act string) { lines, acts = append(lines, line), append(acts, act) }
	if b.State != "ready" {
		add("Bluetooth\t"+orDash(b.State), "")
		add("Bluetooth Settings…", "settings")
		return
	}
	if b.Off {
		add("Bluetooth\toff", "")
		add("Turn Bluetooth on", "on")
		add("Bluetooth Settings…", "settings")
		return
	}
	if len(b.Devs) == 0 {
		add("No devices yet", "")
	}
	for _, d := range b.Devs {
		name := printable(btDisplayName(d.Name, d.Addr))
		switch {
		case d.Connected && d.Battery >= 0:
			add(fmt.Sprintf("▸ %s\t%d%%, connected", name, d.Battery), "disconnect:"+d.Addr)
		case d.Connected:
			add("▸ "+name+"\tconnected", "disconnect:"+d.Addr)
		default:
			add("  "+name+"\tconnect", "connect:"+d.Addr)
		}
	}
	add("", "")
	add("Turn Bluetooth off", "off")
	add("Bluetooth Settings…", "settings")
	return
}

// radioClick handles a click on line i of the Wi-Fi or Bluetooth menu as it
// was drawn; close: the menu goes away.
func (dk *desktop) radioClick(lines, acts []string, i int, bt bool) (close bool) {
	if i < 0 || i >= len(acts) || i >= len(lines) {
		return false
	}
	env := dk.env
	app := "Wi-Fi"
	if bt {
		app = "Bluetooth"
	}
	act, arg, _ := strings.Cut(acts[i], ":")
	// do runs what takes long; what goes wrong becomes a notification.
	do := func(title string, f func(context.Context) error) {
		dk.parent.Go(func(ctx context.Context) {
			if err := f(ctx); err != nil && ctx.Err() == nil {
				_ = notify(ctx, env, app, title, err.Error(), "")
			}
			dk.house.now()
		})
	}
	switch act {
	case "":
		return false
	case "settings":
		dk.openSettings(strings.ToLower(app), "")
	case "netsettings":
		dk.openSettings("network", "")
	case "copy":
		if arg != "" {
			_ = copyClipboard(context.Background(), env, "", []byte(arg))
			dk.house.banner("Copied", arg)
		}
	case "ask":
		dk.openSettings("wi-fi", arg)
	case "scan":
		dk.wifi.look()
		return false
	case "on", "off":
		off := act == "off"
		do("Couldn't switch "+app, func(ctx context.Context) error {
			return setRadios(ctx, env, func(r *radiosPref) {
				if bt {
					r.BluetoothOff = off
				} else {
					r.WiFiOff = off
				}
			})
		})
		return false
	case "leave":
		do("Couldn't leave", func(ctx context.Context) error {
			radio, _, probed, err := findWifi(env)
			if err != nil {
				return err
			}
			if radio == nil {
				return errors.New(probed)
			}
			return radio.Disconnect(ctx)
		})
	case "join":
		do("Couldn't join "+printable(arg), func(ctx context.Context) error {
			saved, err := loadNetworks(ctx, env)
			if err != nil {
				return err
			}
			for _, n := range saved {
				if n.SSID == arg {
					return joinNetwork(ctx, env, n, false)
				}
			}
			return joinNetwork(ctx, env, brcmfmac.Network{SSID: arg}, true)
		})
	case "connect", "disconnect":
		do("Couldn't "+act, func(ctx context.Context) error { return btSwitch(ctx, env, arg, act == "connect") })
	}
	return true
}

// btSwitch connects or disconnects a paired device.
func btSwitch(ctx context.Context, env Env, addr string, on bool) error {
	h, err := findBluetooth(ctx, env)
	if err != nil {
		return err
	}
	a, err := bluetooth.ParseAddr(addr)
	if err != nil {
		return err
	}
	if !on {
		return h.Disconnect(ctx, a)
	}
	for _, b := range h.Bonds() {
		if strings.EqualFold(b.Addr, a.String()) {
			a.Random = b.AddrType == "random"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := h.Connect(ctx, a); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("no answer: wake the device (move it, press a key) and try again")
		}
		return err
	}
	return nil
}
