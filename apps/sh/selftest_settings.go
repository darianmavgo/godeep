package sh

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/kernel/cap"
)

// The self-tests of what the Settings window and the radio menus change,
// on the Mac. They put every choice back. Network names stay out of the
// report.

func clipTime(t0 time.Time) time.Duration { return time.Since(t0).Round(time.Millisecond) }

// testWiFi scans, joins the saved network a person would be put on, gets an
// address, reaches the internet, turns the radio off and on, and joins
// again.
func testWiFi(ctx context.Context, env Env) error {
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	var notes []string
	note := func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }
	fail := func(step string, err error) error {
		return fmt.Errorf("%s: %w\n(%s)", step, err, strings.Join(notes, "; "))
	}
	t0 := time.Now()
	var radio wifiRadio
	why := ""
	wctx, stop := context.WithTimeout(ctx, 40*time.Second)
	up := pollUntil(wctx, func() bool {
		r, _, probed, err := findWifi(env)
		if err != nil {
			why = err.Error()
			return false
		}
		if why = probed; r == nil {
			return false
		}
		radio = r
		why = r.Snapshot().State
		return r.Snapshot().Booted
	})
	stop()
	if !up {
		return fail("the radio", errors.New(why))
	}
	note("radio up after %v", clipTime(t0))

	scan := func() ([]brcmfmac.BSS, error) {
		t0 := time.Now()
		seen, err := radio.Scan(ctx)
		if err != nil {
			return nil, err
		}
		bands, secure, best := map[uint8]int{}, 0, int8(-128)
		for _, b := range seen {
			bands[b.Band]++
			if b.Security != brcmfmac.Open {
				secure++
			}
			best = max(best, b.RSSI)
		}
		note("scan: %d access points in %v, by band %v, %d protected, strongest %d dBm", len(seen), clipTime(t0), bands, secure, best)
		if len(seen) == 0 {
			return nil, errors.New("no networks")
		}
		return seen, nil
	}
	seen, err := scan()
	if err != nil {
		return fail("scan", err)
	}
	if _, err := waitGodeepData(ctx, env, 10*time.Second); err != nil {
		return fail("godeep.db", err)
	}
	saved, err := loadNetworks(ctx, env)
	if err != nil {
		return fail("saved networks", err)
	}
	n, ok := brcmfmac.PickNetwork(saved, seen)
	if !ok {
		return fail("join", fmt.Errorf("none of %d saved networks is in range", len(saved)))
	}
	join := func() error {
		t0 := time.Now()
		if err := joinNetwork(ctx, env, n, false); err != nil {
			return err
		}
		note("joined in %v", clipTime(t0))
		return nil
	}
	if err := join(); err != nil {
		return fail("join", err)
	}
	if err := online(ctx, env, note); err != nil {
		return fail("after joining", err)
	}

	// Off: nothing to see, nothing joined. On: both again.
	if err := radio.SetPower(ctx, false); err != nil {
		return fail("off", err)
	}
	if s := radio.Snapshot(); !s.Off || s.Associated {
		return fail("off", fmt.Errorf("still %+v", s.State))
	}
	if got, err := radio.Scan(ctx); err == nil {
		return fail("off", fmt.Errorf("a scan still finds %d", len(got)))
	}
	t0 = time.Now()
	if err := radio.SetPower(ctx, true); err != nil {
		return fail("on", err)
	}
	note("off and on again (%v)", clipTime(t0))
	if _, err := scan(); err != nil {
		return fail("scan after on", err)
	}
	if err := join(); err != nil {
		return fail("join after on", err)
	}
	if err := online(ctx, env, note); err != nil {
		return fail("after joining again", err)
	}

	// Other name servers, and back.
	s, err := netStack(ctx, env)
	if err != nil {
		return fail("name servers", err)
	}
	up2, err := netPref{Mode: "auto", DNS: []string{"1.1.1.1"}}.setup()
	if err != nil {
		return err
	}
	if err := s.SetUp(up2); err != nil {
		return fail("name servers", err)
	}
	if d := joinAddrs(s.Config().DNS); d != "1.1.1.1" {
		return fail("name servers", fmt.Errorf("they are %s", d))
	}
	if err := lookup(ctx, env); err != nil {
		return fail("other name servers", err)
	}
	if err := applyNet(ctx, env); err != nil {
		return fail("name servers back", err)
	}
	if err := lookup(ctx, env); err != nil {
		return fail("name servers back", err)
	}
	note("own name servers and back ok")

	// The address the network gave, as a fixed one, and back.
	lease := s.Config()
	fixed, err := netPref{Mode: "manual", Address: lease.Addr.String(), Router: lease.Gateway.String(), DNS: []string{"1.1.1.1"}}.setup()
	if err != nil {
		return fail("fixed address", err)
	}
	if err := s.SetUp(fixed); err != nil {
		return fail("fixed address", err)
	}
	if err := online(ctx, env, note); err != nil {
		return fail("fixed address", err)
	}
	if s.Source() != "manual" {
		return fail("fixed address", fmt.Errorf("it is from %s", s.Source()))
	}
	if err := applyNet(ctx, env); err != nil {
		return fail("automatic address", err)
	}
	if !pollUntil(ctx, func() bool { return strings.HasPrefix(s.Source(), "dhcp") }) {
		return fail("automatic address", fmt.Errorf("it is from %s", s.Source()))
	}
	if err := online(ctx, env, note); err != nil {
		return fail("automatic address", err)
	}

	// A wrong password says so, and the right one still works after it.
	if n.Passphrase != "" {
		t0 = time.Now()
		bad := n
		bad.Passphrase = "not-the-password"
		err := joinNetwork(ctx, env, bad, false)
		if err == nil {
			return fail("wrong password", errors.New("joined"))
		}
		if !strings.Contains(err.Error(), "password") {
			return fail("wrong password", err)
		}
		note("wrong password: %q after %v", strings.ReplaceAll(err.Error(), printable(n.SSID), "it"), clipTime(t0))
		if err := join(); err != nil {
			return fail("join after a wrong password", err)
		}
	}
	return passed{strings.Join(notes, "; ")}
}

func lookup(ctx context.Context, env Env) error {
	r, ok := env.Net.(cap.Resolver)
	if !ok {
		return errors.New("no resolver")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err := r.LookupHost(ctx, "example.com")
	return err
}

// online waits for an address from the network and uses it.
func online(ctx context.Context, env Env, note func(string, ...any)) error {
	s, err := netStack(ctx, env)
	if err != nil {
		return err
	}
	t0 := time.Now()
	actx, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	if !pollUntil(actx, func() bool {
		c := s.Config()
		return c.Addr.IsValid() && !c.Addr.Addr().IsLinkLocalUnicast() && c.Gateway.IsValid()
	}) {
		return fmt.Errorf("no address: %v (%s)", s.Config(), s.Source())
	}
	note("address (%s) after %v", s.Source(), clipTime(t0))
	t0 = time.Now()
	var last error
	if !pollUntil(actx, func() bool { last = lookup(actx, env); return last == nil }) {
		return fmt.Errorf("no name server answers: %w", last)
	}
	c, err := env.Net.Dial(actx, "tcp", "example.com:80")
	if err != nil {
		return fmt.Errorf("no connection: %w", err)
	}
	_ = c.Close()
	note("internet after %v", clipTime(t0))
	return nil
}

// testBluetooth scans, turns the radio off and on and scans again. A paired
// device only connects when someone uses it: that is reported, not asked.
func testBluetooth(ctx context.Context, env Env) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	h, err := findBluetooth(ctx, env)
	if err != nil {
		return err
	}
	if !pollUntil(ctx, func() bool { return h.Snapshot().State == "ready" }) {
		return fmt.Errorf("the radio is %s", h.Snapshot().State)
	}
	var notes []string
	scan := func(what string) error {
		seen, err := h.Scan(ctx, 8*time.Second)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		named, classic := 0, 0
		for _, a := range seen {
			if a.Name != "" {
				named++
			}
			if a.Classic {
				classic++
			}
		}
		notes = append(notes, fmt.Sprintf("%s: %d devices, %d with a name, %d classic", what, len(seen), named, classic))
		if len(seen) == 0 {
			return fmt.Errorf("%s: nothing in range", what)
		}
		return nil
	}
	if err := scan("scan"); err != nil {
		return err
	}
	if err := h.SetPower(ctx, false); err != nil {
		return fmt.Errorf("off: %w", err)
	}
	if s := h.Snapshot(); !s.Off || len(s.Conns) > 0 {
		return fmt.Errorf("off: still on, %d connections", len(s.Conns))
	}
	if _, err := h.Scan(ctx, time.Second); err == nil {
		return errors.New("off: a scan still works")
	}
	if err := h.SetPower(ctx, true); err != nil {
		return fmt.Errorf("on: %w", err)
	}
	if err := scan("after off and on"); err != nil {
		return err
	}
	s := h.Snapshot()
	notes = append(notes, fmt.Sprintf("%d paired, %d connected", len(h.Bonds()), len(s.Conns)))
	return passed{strings.Join(notes, "; ")}
}

func testSettings(ctx context.Context, env Env) error {
	return onDesktop(ctx, env, 130*time.Second, func(t *deskTest) error {
		return t.steps("settings ", []deskStep{
			{"battery", t.battery}, {"charge limit", t.chargeLimit}, {"power modes", t.powerModes},
			{"microphone", t.microphone}, {"text size", t.textSize}, {"scale", t.scale}, {"panes", t.panes}, {"sleep", t.sleep},
		})
	})
}

func (t *deskTest) note(f string, a ...any) { t.notes = append(t.notes, fmt.Sprintf(f, a...)) }

// choose changes a choice as the Settings window does; back undoes it.
func choose[T any](t *deskTest, key string, def T, change func(*T)) (back func(), err error) {
	was, err := changePref(t.ctx, t.env, key, def, nil)
	if err != nil {
		return nil, err
	}
	_, err = changePref(t.ctx, t.env, key, def, func(p *T) error { change(p); return nil })
	return func() {
		_, _ = changePref(context.WithoutCancel(t.ctx), t.env, key, def, func(p *T) error { *p = was; return nil })
	}, err
}

func (t *deskTest) eventually(what string, d time.Duration, ok func() bool) error {
	ctx, cancel := context.WithTimeout(t.ctx, d)
	defer cancel()
	if !pollUntil(ctx, ok) {
		return fmt.Errorf("no %s after %v", what, d)
	}
	return nil
}

func (t *deskTest) battery() error {
	b, ok := find[batteryReader](t.env)
	if !ok {
		return errors.New("no battery driver")
	}
	s, err := b.Battery(t.ctx)
	if err != nil {
		return err
	}
	t.note("%s; health %d%%, %d cycles, charges to %d%%, charger %v, lid closed %v", batteryLine(s), s.Health, s.Cycles, s.Limit, s.External, s.LidClosed)
	if s.Percent < 1 || s.Percent > 100 || s.Health < 30 || s.Cycles < 1 || s.Cycles > 5000 || s.Limit == 0 {
		return fmt.Errorf("implausible: %+v", s)
	}
	return nil
}

func (t *deskTest) chargeLimit() error {
	b, ok := find[interface {
		chargeLimiter
		ChargeLimit(context.Context) (int, error)
	}](t.env)
	if !ok {
		return errors.New("no charge limit")
	}
	was, err := b.ChargeLimit(t.ctx)
	if err != nil {
		return err
	}
	other := 80
	if was < 100 {
		other = 100
	}
	for _, v := range []int{other, was} {
		if err := b.SetChargeLimit(t.ctx, v); err != nil {
			return fmt.Errorf("%d%%: %w", v, err)
		}
		if got, err := b.ChargeLimit(t.ctx); err != nil || got != v {
			return fmt.Errorf("set %d%%, it is %d%%, %v", v, got, err)
		}
	}
	return nil
}

// sums times a fixed amount of work on one core.
func sums() time.Duration {
	t0 := time.Now()
	x := uint64(t0.UnixNano())
	for range 60_000_000 {
		x = x*6364136223846793005 + 1442695040888963407
	}
	if x == 0 {
		return 0
	}
	return time.Since(t0)
}

func (t *deskTest) powerModes() error {
	c, ok := find[cpuModes](t.env)
	if !ok {
		return errors.New("no processor speed driver")
	}
	var took [2]time.Duration
	for i, mode := range []string{"low", "high"} {
		back, err := choose(t, "energy", defEnergy, func(e *energyPref) { e.BatteryMode, e.ChargerMode = mode, mode })
		if err != nil {
			return err
		}
		err = t.eventually(mode+" mode", 4*time.Second, func() bool { return c.PowerMode() == mode })
		t.wait(500 * time.Millisecond)
		_ = sums() // time to speed up, where it may
		took[i] = min(sums(), sums())
		back()
		if err != nil {
			return err
		}
	}
	t.note("the same work: low power %v, fast %v", took[0].Round(time.Millisecond), took[1].Round(time.Millisecond))
	if took[0] < took[1]*5/4 {
		return errors.New("low power isn't slower")
	}
	return nil
}

func (t *deskTest) microphone() error {
	names := micNames(t.env)
	t.note("microphones: %s", strings.Join(names, ", "))
	if len(names) == 0 {
		return errors.New("no microphone")
	}
	defer func() {
		p, _ := changePref(context.WithoutCancel(t.ctx), t.env, "mic", defMic, nil)
		tuneMic(t.env, p)
	}()
	level := func(p micPref) (float64, error) {
		// Stored, as Settings does: the desktop hands what is stored to the
		// driver whenever anything in the database changes.
		back, err := choose(t, "mic", defMic, func(m *micPref) { m.Level, m.Muted = p.Level, p.Muted })
		if err != nil {
			return 0, err
		}
		defer back()
		rate, n, skip := 0, 0, 0
		var sum, sq float64
		ctx, cancel := context.WithTimeout(t.ctx, 8*time.Second)
		defer cancel()
		err = recordMic(ctx, t.env, p, func(r int) { rate = r }, func(s []float32) bool {
			if skip < rate/4 { // it settles
				skip += len(s)
				return true
			}
			for _, v := range s {
				sum += float64(v)
				sq += float64(v) * float64(v)
			}
			n += len(s)
			return n < rate
		})
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, errors.New("no sound arrived")
		}
		m := sum / float64(n)
		return math.Sqrt(max(0, sq/float64(n)-m*m)), nil
	}
	normal, err := level(micPref{Level: 100})
	if err != nil {
		return err
	}
	loud, err := level(micPref{Level: 400})
	if err != nil {
		return fmt.Errorf("level 400: %w", err)
	}
	muted, err := level(micPref{Level: 100, Muted: true})
	if err != nil {
		return fmt.Errorf("muted: %w", err)
	}
	t.note("room %.6f, at level 400 %.6f, muted %g", normal, loud, muted)
	if normal == 0 || muted != 0 {
		return errors.New("mute or the microphone doesn't work")
	}
	return nil
}

func (t *deskTest) textSize() error {
	was := t.dk.style.Load()
	want := 140
	if was.text == want {
		want = 100
	}
	back, err := choose(t, "displays", defDisplays, func(d *displaysPref) { d.Text = want })
	if err != nil {
		return err
	}
	defer back()
	if err := t.key("super+enter"); err != nil {
		return err
	}
	if _, err := t.until("terminal", 5*time.Second, func(s LookState) bool { return len(s.Terminals) > 0 }); err != nil {
		return err
	}
	if err := t.eventually("larger text", 4*time.Second, func() bool { return t.dk.style.Load().text == want }); err != nil {
		return err
	}
	if err := t.look(LookReq{Op: "type", Text: "battery\n"}); err != nil {
		return err
	}
	t.wait(time.Second)
	if err := t.picture("settings text large"); err != nil {
		return err
	}
	back()
	return t.eventually("end of the larger text", 4*time.Second, func() bool { return t.dk.style.Load().text == was.text })
}

func (t *deskTest) scale() error {
	was := t.dk.style.Load().scale
	back, err := choose(t, "displays", defDisplays, func(d *displaysPref) { d.Scale = was + 1 })
	if err != nil {
		return err
	}
	defer back()
	if err := t.eventually("larger scale", 4*time.Second, func() bool { return t.dk.style.Load().scale == was+1 }); err != nil {
		return err
	}
	if err := t.picture("settings scale large"); err != nil {
		return err
	}
	if err := t.checkBar(fmt.Sprintf("macos scale %d", was+1)); err != nil {
		return err
	}
	back()
	return t.eventually("end of the larger scale", 4*time.Second, func() bool { return t.dk.style.Load().scale == was })
}

// panes opens every pane with the system's real state and keeps a picture.
func (t *deskTest) panes() error {
	open := func(s LookState) bool { return window(s, settingsTitle) != nil }
	shut := func(s LookState) bool { return window(s, settingsTitle) == nil }
	t0 := time.Now()
	_ = deskPref(t.ctx, t.st, "mic", defMic)
	one := time.Since(t0)
	t0 = time.Now()
	if _, err := deskChoices(t.ctx, t.env); err != nil {
		return err
	}
	all := time.Since(t0)
	t0 = time.Now()
	_, _ = netStackNow(t.ctx, t.env)
	t.note("one choice takes %v to read, all %v, the network's state %v", one.Round(100*time.Microsecond), all.Round(100*time.Microsecond), time.Since(t0).Round(100*time.Microsecond))
	t0 = time.Now()
	_ = readSys(t.ctx, t.env)
	t1 := time.Now()
	_ = readBattery(t.ctx, t.env)
	t.note("a pane's values take %v, the battery's %v", t1.Sub(t0).Round(time.Millisecond), time.Since(t1).Round(time.Millisecond))
	if t1.Sub(t0) > time.Second {
		return errors.New("the panes' values come too late for their pictures")
	}
	for _, p := range settingsPanes {
		t.dk.openSettings(p.id, "")
		if _, err := t.until("Settings window", 5*time.Second, open); err != nil {
			return fmt.Errorf("%s: %w", p.id, err)
		}
		d := 1500 * time.Millisecond
		if p.id == "wi-fi" || p.id == "bluetooth" {
			d = 5 * time.Second // it looks for networks and devices
		}
		t.wait(d)
		if err := t.picture("settings pane " + p.id); err != nil {
			return err
		}
		if err := t.key("super+w"); err != nil {
			return err
		}
		if _, err := t.until("end of Settings", 5*time.Second, shut); err != nil {
			return fmt.Errorf("%s: %w", p.id, err)
		}
	}
	return nil
}

// sleep lets the screen dim, go off and come back, as if minutes had gone
// by, and then sends it to sleep by command.
func (t *deskTest) sleep() error {
	env, in := t.env, &t.dk.input
	b, ok := find[backlight](env)
	if !ok {
		return errors.New("no backlight")
	}
	if _, lid := powerNow(env); lid {
		return errors.New("the lid is closed")
	}
	l, err := findKbdLight(env)
	if err != nil {
		return err
	}
	keys := l.Get()
	defer l.Set(keys)
	l.Set(30)
	back, err := choose(t, "energy", defEnergy, func(e *energyPref) { e.Battery, e.Charger = 5, 5 })
	if err != nil {
		return err
	}
	defer back()
	t.wait(1500 * time.Millisecond) // the housekeeper reads it
	nits := b.Brightness()
	if s, err := t.dk.lookState(t.ctx); err != nil || s.Dim != 0 || nits <= nitsMin {
		return fmt.Errorf("the screen isn't on to begin with: dim %d, %d nits, %v", s.Dim, nits, err)
	}
	idle := func(d time.Duration) { in.set(d); t.dk.house.now() }
	dim := func(want int) error {
		_, err := t.until(fmt.Sprintf("screen at dim %d", want), 4*time.Second, func(s LookState) bool { return s.Dim == want })
		return err
	}
	awake := func(how string) error {
		t0 := time.Now()
		t.dk.touched()
		if err := dim(0); err != nil {
			return fmt.Errorf("%s: %w", how, err)
		}
		took := clipTime(t0)
		if n := b.Brightness(); n != nits || l.Get() != 30 {
			return fmt.Errorf("%s: %d nits (were %d), keyboard light %d%% (was 30)", how, n, nits, l.Get())
		}
		t.note("%s: back in %v", how, took)
		return nil
	}
	asleep := func() error {
		if err := dim(100); err != nil {
			return err
		}
		if n := b.Brightness(); n >= nits || l.Get() != 0 {
			return fmt.Errorf("asleep with %d nits, keyboard light %d%%", n, l.Get())
		}
		if c, ok := find[cpuModes](env); ok && c.PowerMode() != "low" {
			return fmt.Errorf("asleep in %s mode", c.PowerMode())
		}
		return nil
	}
	idle(5*time.Minute - 12*time.Second)
	if err := dim(dimPercent); err != nil {
		return err
	}
	if err := awake("dimmed"); err != nil {
		return err
	}
	idle(6 * time.Minute)
	if err := asleep(); err != nil {
		return err
	}
	t.note("idle: %d nits became %d", nits, b.Brightness())
	if err := awake("idle"); err != nil {
		return err
	}
	awakeCount := awakeHold()
	idle(6 * time.Minute)
	t.wait(1500 * time.Millisecond)
	s, err := t.dk.lookState(t.ctx)
	awakeCount()
	if err != nil || s.Dim != 0 {
		return fmt.Errorf("caffeinate doesn't hold the screen on (dim %d), %v", s.Dim, err)
	}
	t.dk.touched()
	t.dk.sleepNow()
	if err := asleep(); err != nil {
		return fmt.Errorf("sleep: %w", err)
	}
	t.wait(sleepGrace + 200*time.Millisecond)
	return awake("sleep")
}

func awakeHold() (release func()) {
	awake.Add(1)
	return func() { awake.Add(-1) }
}
