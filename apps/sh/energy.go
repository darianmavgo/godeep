package sh

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/sleep"
	"godeep/drivers/apple/smc"
	"godeep/kernel/proc"
)

// Battery, speed and the screen when nobody is there: desktop.prefs key
// energy. The housekeeper applies it.
//
// godeep's sleep is a light one: the picture is black with the backlight at
// its least, the keyboard light is off and the processors stay slow.
// Programs go on, the network stays up, and a key, the trackpad or opening
// the lid brings everything back at once. Nothing asks for a password.

type energyPref struct {
	Battery     int    `json:"battery"` // minutes until the screen goes off; 0: never
	Charger     int    `json:"charger"`
	Lid         string `json:"lid"`          // closing it: sleep, nothing
	BatteryMode string `json:"battery_mode"` // cpufreq's modes: auto, low, high
	ChargerMode string `json:"charger_mode"`
	ChargeLimit int    `json:"charge_limit,omitempty"` // percent; 0: left as it is
}

var defEnergy = energyPref{Battery: 5, Charger: 10, Lid: "sleep", BatteryMode: "auto", ChargerMode: "auto"}

var powerModes = []string{"low", "auto", "high"}

func (e energyPref) check() error {
	switch {
	case e.Battery < 0 || e.Charger < 0 || e.Battery > 24*60 || e.Charger > 24*60:
		return errors.New("the screen goes off after 1 to 1440 minutes, or never")
	case e.Lid != "sleep" && e.Lid != "nothing":
		return errors.New("closing the lid does sleep or nothing")
	case !slices.Contains(powerModes, e.BatteryMode) || !slices.Contains(powerModes, e.ChargerMode):
		return errors.New("the power modes are low, auto and high")
	case e.ChargeLimit != 0 && e.ChargeLimit != 80 && e.ChargeLimit != 100:
		return errors.New("the battery charges to 80 or 100 percent")
	}
	return nil
}

// lastInput is when the person last did something.
type lastInput struct {
	at     atomic.Int64 // after inputEpoch
	asleep atomic.Bool
	sleep  atomic.Bool // sleep was asked for
}

// inputEpoch is where lastInput counts from. Wall time won't do: the clock
// jumps by years when the network gives godeep the time.
var inputEpoch = time.Now()

// set notes that the person did something ago.
func (l *lastInput) set(ago time.Duration) { l.at.Store(int64(time.Since(inputEpoch) - ago)) }

func (l *lastInput) time() time.Time { return inputEpoch.Add(time.Duration(l.at.Load())) }

// touched is called for everything the person does.
func (dk *desktop) touched() {
	dk.input.set(0)
	if dk.input.asleep.Load() {
		dk.house.now()
	}
}

// sleepNow puts the screen out.
func (dk *desktop) sleepNow() {
	dk.input.sleep.Store(true)
	dk.house.now()
}

// awake counts the programs that keep the screen on (caffeinate), and
// sleepAsked is the battery command's.
var (
	awake      atomic.Int32
	sleepAsked atomic.Bool
)

type screenStage int

const (
	lit screenStage = iota
	dimmed
	dark
)

const (
	dimFor     = 20 * time.Second // the screen is dim this long before it goes off
	dimPercent = 55
	// sleepGrace: what asked for sleep (a key going up, a click) doesn't
	// end it.
	sleepGrace = time.Second
	// defaultWakeNits is the brightness restored on wake when the panel's
	// pre-sleep brightness was unknown (0, before any manual adjustment) or
	// already clamped down at the minimum.
	defaultWakeNits = 250
	minWakeNits     = 10
	// powerTapMax is the longest Touch ID / power button press that toggles
	// light sleep; longer holds belong to the board's clean-shutdown timer.
	powerTapMax = 1500 * time.Millisecond

	// Lid-closed safety thresholds: until hardware S2Idle/S3 suspend exists,
	// closing the lid on battery or letting a closed laptop heat up must
	// cleanly shut down instead of overheating and draining the battery.
	lidBatteryPowerOff    = 15 * time.Minute
	lidCriticalBatteryPct = 5
	lidHotBatteryC        = 75.0
	lidHotChargerC        = 85.0
	lidTempPollEvery      = 10 * time.Second
)

// lidSafetyFacts is what decides whether a closed laptop must shut down to
// protect its battery and thermals.
type lidSafetyFacts struct {
	lid        bool
	lidPref    string
	monitor    bool
	charger    bool
	hasBattery bool
	batteryPct int
	closedAt   time.Time
	tempC      float64 // warmest SMC sensor (°C); 0 if unavailable
}

// shouldLidShutdown reports whether the closed laptop should cleanly power off
// now, returning a human-readable reason for the kernel log.
func shouldLidShutdown(now time.Time, f lidSafetyFacts) (string, bool) {
	if !f.lid || f.lidPref != "sleep" || f.monitor {
		return "", false
	}
	hotLimit := lidHotBatteryC
	if f.charger {
		hotLimit = lidHotChargerC
	}
	if f.tempC >= hotLimit {
		return fmt.Sprintf("lid closed and hot (%.0f°C >= %.0f°C): shutting down", f.tempC, hotLimit), true
	}
	if !f.charger && f.hasBattery && f.batteryPct <= lidCriticalBatteryPct {
		return fmt.Sprintf("lid closed with critical battery (%d%%): shutting down", f.batteryPct), true
	}
	if !f.charger && !f.closedAt.IsZero() && now.Sub(f.closedAt) >= lidBatteryPowerOff {
		return fmt.Sprintf("lid closed on battery for %v: shutting down", now.Sub(f.closedAt).Round(time.Second)), true
	}
	return "", false
}

// powerFacts is what decides about the screen.
type powerFacts struct {
	idle    time.Duration
	charger bool
	lid     bool // closed
	monitor bool // a second one is showing the desktop
	awake   bool // a program keeps the screen on
	window  bool // godeep's screen is a window of another computer's
}

// stage is what the screen should be.
func (e energyPref) stage(f powerFacts) screenStage {
	if f.lid && e.Lid == "sleep" && !f.monitor {
		return dark
	}
	mins := e.Battery
	if f.charger {
		mins = e.Charger
	}
	if mins == 0 || f.awake || f.window {
		return lit
	}
	after := time.Duration(mins) * time.Minute
	switch {
	case f.idle >= after:
		return dark
	case f.idle >= after-dimFor:
		return dimmed
	}
	return lit
}

// mode is the processors'.
func (e energyPref) mode(charger bool, s screenStage) string {
	switch {
	case s == dark:
		return "low"
	case charger:
		return e.ChargerMode
	}
	return e.BatteryMode
}

// powerState is the housekeeper's.
type powerState struct {
	pref        energyPref
	stage       screenStage
	asked       time.Time // sleep was asked for then; zero: it wasn't
	lid         bool
	lidClosedAt time.Time // when the lid became closed; zero when open
	lidTempAt   time.Time // last SMC thermal sample while lid is closed
	lidTempC    float64   // warmest SMC sensor (°C) from last sample
	lidHalted   bool      // clean shutdown already requested for lid safety
	limit       int       // the charge limit that was set
	nits        int       // the brightness to go back to
	keys        int       // the keyboard light's
	prevMode    string    // cpufreq power mode saved on sleep entry, restored on wake
	panelOff    bool      // optional display panel power-off hook was invoked
	btnAt       time.Time // when the power button went down
	btnWoke     bool      // this press already woke the screen
}

type smcEventSource interface {
	SubscribeEvents(ctx context.Context) <-chan smc.Event
}

type smcTempReader interface {
	Temperatures(ctx context.Context) []smc.TempReading
}

// handleSMCEvent processes a decoded SMC lid or power-button notification for
// light sleep/wake. It returns true when the housekeeper should run a pass now.
func handleSMCEvent(now time.Time, ev smc.Event, p *powerState, in *lastInput) bool {
	switch ev.Kind {
	case smc.EventLid:
		if !ev.Pressed { // lid opened: wake immediately
			in.set(0)
			p.asked = time.Time{}
			p.lidClosedAt = time.Time{}
			p.lidTempC = 0
		}
		return true
	case smc.EventPowerButton:
		if ev.Pressed {
			p.btnAt = now
			if p.stage != lit || in.asleep.Load() {
				p.btnWoke = true
				p.asked = time.Time{}
				in.set(0)
				return true
			}
			p.btnWoke = false
			return false
		}
		wasAt, woke := p.btnAt, p.btnWoke
		p.btnAt, p.btnWoke = time.Time{}, false
		if woke || wasAt.IsZero() {
			return false
		}
		if d := now.Sub(wasAt); d >= 0 && d < powerTapMax && p.stage == lit && !in.asleep.Load() {
			in.sleep.Store(true)
			return true
		}
	}
	return false
}

type cpuModes interface {
	SetPowerMode(mode string) error
	PowerMode() string
}

// panelPower is an optional display-device hook for cutting panel power during
// light sleep and bringing it back immediately on wake.
type panelPower interface {
	SetPanelPower(ctx context.Context, on bool) error
}

// panelPowerState is an alternate optional display-device power hook matching
// DCP/IOMFB naming. It is only probed on the backlight display device so radio
// devices (which use SetPower) are never affected.
type panelPowerState interface {
	SetPowerState(ctx context.Context, on bool) error
}

func find[T any](env Env) (T, bool) {
	var zero T
	if env.Dev == nil {
		return zero, false
	}
	for _, s := range env.Dev.List() {
		if v, ok := s.Service.(T); ok {
			return v, true
		}
	}
	return zero, false
}

// onCharger says whether a charger is connected; a driver that doesn't know
// has only the charging.
func onCharger(service any, charging bool) bool {
	if e, ok := service.(interface{ External() bool }); ok {
		return charging || e.External()
	}
	return charging
}

// powerNow is the charger and the lid (a computer without a battery is on
// a charger).
func powerNow(env Env) (charger, lidClosed bool) {
	charger, lidClosed, _, _ = powerSnapshot(env)
	return charger, lidClosed
}

func powerSnapshot(env Env) (charger, lidClosed bool, batteryPct int, hasBattery bool) {
	p, ok := find[powerSnapper](env)
	if !ok {
		return true, false, 0, false
	}
	pct, charging, lid, ok := p.PowerStatus()
	if !ok {
		return true, false, 0, false
	}
	return onCharger(p, charging), lid, pct, pct > 0
}

func maxTempC(ctx context.Context, env Env) float64 {
	tr, ok := find[smcTempReader](env)
	if !ok {
		return 0
	}
	tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	var hottest float64
	for _, r := range tr.Temperatures(tctx) {
		if float64(r.TempC) > hottest && r.TempC < 150 {
			hottest = float64(r.TempC)
		}
	}
	return hottest
}

// energy does one round of it.
func (h *housekeeper) energy(ctx context.Context) {
	p, in := &h.power, &h.dk.input
	env := h.dk.env
	now := time.Now()
	charger, lid, batPct, hasBat := powerSnapshot(env)
	if p.lid && !lid { // opening it is doing something
		in.set(0)
		p.asked = time.Time{}
		p.lidClosedAt = time.Time{}
		p.lidTempC = 0
	} else if lid && p.lidClosedAt.IsZero() {
		p.lidClosedAt = now
	}
	p.lid = lid
	if in.sleep.Swap(false) || sleepAsked.Swap(false) {
		p.asked = now
	}
	last := in.time()
	if !p.asked.IsZero() && last.After(p.asked.Add(sleepGrace)) {
		p.asked = time.Time{}
	}
	_, light := find[backlight](env)
	want := p.pref.stage(powerFacts{idle: time.Since(last), charger: charger, lid: lid, monitor: h.monitor != nil, awake: awake.Load() > 0, window: !light})
	if !p.asked.IsZero() {
		want = dark
	}
	if p.pref.ChargeLimit != 0 && p.pref.ChargeLimit != p.limit {
		if b, ok := find[chargeLimiter](env); ok {
			p.limit = p.pref.ChargeLimit // once, also when it fails
			if err := b.SetChargeLimit(ctx, p.limit); err != nil && env.Log != nil {
				fmt.Fprintf(recorder{env.Log}, "battery: charge limit: %v\n", err)
			}
		}
	}
	if want != p.stage {
		dim := map[screenStage]int{dimmed: dimPercent, dark: 100}[want]
		if want == dark {
			// Black out and pause compositor first while the panel is still on,
			// then drop CPU speed, backlight, keyboard light, and panel power.
			_ = h.dk.m.SetDim(ctx, dim)
			h.goDark(ctx)
			p.stage = dark
			in.asleep.Store(true)
		} else if p.stage == dark {
			// Power the panel back on and restore CPU/backlight first, then
			// unpause and repaint the desktop onto the live panel.
			h.wakeUp(ctx)
			if h.dk.m.SetDim(ctx, dim) == nil {
				p.stage = want
				in.asleep.Store(want != lit)
			}
		} else if h.dk.m.SetDim(ctx, dim) == nil {
			p.stage = want
			in.asleep.Store(want != lit)
		}
	}
	if c, ok := find[cpuModes](env); ok {
		if m := p.pref.mode(charger, want); m != c.PowerMode() {
			_ = c.SetPowerMode(m)
		}
	}
	if lid && p.pref.Lid == "sleep" && h.monitor == nil && !p.lidHalted {
		if now.Sub(p.lidTempAt) >= lidTempPollEvery {
			p.lidTempAt = now
			p.lidTempC = maxTempC(ctx, env)
		}
		if reason, halt := shouldLidShutdown(now, lidSafetyFacts{
			lid:        lid,
			lidPref:    p.pref.Lid,
			monitor:    h.monitor != nil,
			charger:    charger,
			hasBattery: hasBat,
			batteryPct: batPct,
			closedAt:   p.lidClosedAt,
			tempC:      p.lidTempC,
		}); halt && env.Halt != nil {
			p.lidHalted = true
			if env.Log != nil {
				fmt.Fprintf(recorder{env.Log}, "energy: %s\n", reason)
			}
			env.Halt()
		}
	}
}

// setDisplayPanelPower invokes an optional panel power hook on the display
// device. Returns true when a hook existed and succeeded.
func setDisplayPanelPower(ctx context.Context, env Env, on bool) bool {
	if b, ok := find[backlight](env); ok {
		if pp, ok := any(b).(panelPower); ok {
			return pp.SetPanelPower(ctx, on) == nil
		}
		if ps, ok := any(b).(panelPowerState); ok {
			return ps.SetPowerState(ctx, on) == nil
		}
	}
	if pp, ok := find[panelPower](env); ok {
		return pp.SetPanelPower(ctx, on) == nil
	}
	return false
}

// enterSleep drops backlight to 0, powers off the display panel if supported,
// turns off keyboard lighting, and switches cpufreq to "low" mode while
// remembering the previous power mode for immediate restoration on wake.
func enterSleep(ctx context.Context, env Env, p *powerState) {
	p.nits, p.keys, p.panelOff, p.prevMode = 0, 0, false, ""
	if c, ok := find[cpuModes](env); ok {
		if cur := c.PowerMode(); cur != "" {
			p.prevMode = cur
		}
		if c.PowerMode() != "low" {
			_ = c.SetPowerMode("low")
		}
	}
	if b, ok := find[backlight](env); ok {
		if n := b.Brightness(); n >= minWakeNits {
			p.nits = n
		} else {
			p.nits = defaultWakeNits
		}
		_, _ = b.SetBrightness(ctx, 0) // drop backlight to 0 / panel minimum
	}
	if setDisplayPanelPower(ctx, env, false) {
		p.panelOff = true
	}
	if l, err := findKbdLight(env); err == nil {
		p.keys = l.Get()
		l.Set(0)
	}
}

// leaveSleep restores the previous cpufreq mode, powers the panel back on if
// needed, and restores backlight and keyboard lighting immediately on wake
// (sub-second, password-free).
func leaveSleep(ctx context.Context, env Env, p *powerState, charger bool) {
	if c, ok := find[cpuModes](env); ok {
		target := p.prevMode
		if target == "" {
			target = p.pref.mode(charger, lit)
		}
		if target != "" && target != c.PowerMode() {
			_ = c.SetPowerMode(target)
		}
	}
	p.prevMode = ""
	if p.panelOff {
		_ = setDisplayPanelPower(ctx, env, true)
		p.panelOff = false
	}
	if p.nits > 0 {
		if b, ok := find[backlight](env); ok {
			_, _ = b.SetBrightness(ctx, p.nits)
		}
	}
	if p.keys > 0 {
		if l, err := findKbdLight(env); err == nil {
			l.Set(p.keys)
		}
	}
	p.nits, p.keys = 0, 0
}

// goDark turns the lights down and puts cpufreq into low-power mode.
func (h *housekeeper) goDark(ctx context.Context) {
	enterSleep(ctx, h.dk.env, &h.power)
}

// wakeUp restores power mode, panel, and lights immediately.
func (h *housekeeper) wakeUp(ctx context.Context) {
	charger, _ := powerNow(h.dk.env)
	leaveSleep(ctx, h.dk.env, &h.power, charger)
}

type chargeLimiter interface {
	SetChargeLimit(ctx context.Context, percent int) error
}

type batteryReader interface {
	Battery(ctx context.Context) (smc.Battery, error)
}

const batteryUsage = `usage: battery                              the battery and how it is used
       battery limit 80|100                 charge to 80 percent only, or full
       battery mode [battery|charger] low|auto|high
       battery screen [battery|charger] MINUTES|never
       battery lid sleep|nothing            what closing the lid does
       battery sleep                        screen and keyboard light off now
       battery s2r probe|deep [--force]     inspect or attempt opt-in t6000 deep sleep`

func init() {
	builtins["battery"] = builtin{"battery [limit 80|100 | mode [battery|charger] low|auto|high | screen [battery|charger] MINUTES|never | lid sleep|nothing | sleep | s2r probe|deep]: the battery, its charge limit, power modes, screen off, and opt-in S2R", batteryCmd}
	builtins["caffeinate"] = builtin{"caffeinate [MINUTES]: keep the screen on until ^C, or for MINUTES", caffeinate}
}

func (e *energyPref) set(args []string) error {
	bad := errors.New(batteryUsage)
	if len(args) < 2 {
		return bad
	}
	onBattery, onChargerToo := true, true
	v := args[len(args)-1]
	if len(args) == 3 {
		switch args[1] {
		case "battery":
			onChargerToo = false
		case "charger":
			onBattery = false
		default:
			return bad
		}
	} else if len(args) != 2 {
		return bad
	}
	switch args[0] {
	case "limit":
		n, err := strconv.Atoi(strings.TrimSuffix(v, "%"))
		if v == "off" {
			n, err = 100, nil
		}
		if err != nil || len(args) != 2 {
			return bad
		}
		e.ChargeLimit = n
	case "lid":
		if len(args) != 2 {
			return bad
		}
		e.Lid = v
	case "mode":
		if onBattery {
			e.BatteryMode = v
		}
		if onChargerToo {
			e.ChargerMode = v
		}
	case "screen":
		n, err := strconv.Atoi(v)
		if v == "never" {
			n, err = 0, nil
		}
		if err != nil {
			return bad
		}
		if onBattery {
			e.Battery = n
		}
		if onChargerToo {
			e.Charger = n
		}
	default:
		return bad
	}
	return e.check()
}

func batteryCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) >= 1 && args[0] == "s2r" {
		type s2rCtl interface {
			Preflight() sleep.PreflightReport
			EnterDeepSleep(ctx context.Context, force bool) error
		}
		sc, ok := find[s2rCtl](env)
		if !ok {
			return errors.New("battery s2r: no t6000 sleep controller on this machine")
		}
		sub := "probe"
		if len(args) >= 2 {
			sub = args[1]
		}
		switch sub {
		case "probe", "status":
			r := sc.Preflight()
			fmt.Fprintf(env.out(), "t6000 S2R: enabled=%v ready=%v hooks=%v\n", r.Enabled, r.Ready, r.Hooks)
			fmt.Fprintf(env.out(), "  pmgr=%#x pmgr-east=%#x pmgr-mini=%#x mcc=%#x wdt=%#x aic=%#x smc=%#x\n",
				r.PMGR, r.PMGREast, r.PMGRMini, r.MCC, r.WDT, r.AIC, r.SMC)
			if len(r.Missing) > 0 {
				fmt.Fprintf(env.out(), "  missing: %s\n", strings.Join(r.Missing, ", "))
			}
			fmt.Fprintf(env.out(), "  note: %s\n", r.Warning)
			return nil
		case "deep":
			force := len(args) == 3 && (args[2] == "--force" || args[2] == "-force")
			if len(args) > 3 || (len(args) == 3 && !force) {
				return errors.New(batteryUsage)
			}
			return sc.EnterDeepSleep(ctx, force)
		default:
			return errors.New(batteryUsage)
		}
	}
	if len(args) == 1 && args[0] == "sleep" {
		sleepAsked.Store(true)
		return nil
	}
	if len(args) == 2 && args[0] == "limit" { // now, so that what goes wrong is said
		e := defEnergy
		if err := e.set(args); err != nil {
			return err
		}
		b, ok := find[chargeLimiter](env)
		if !ok {
			return errors.New("no battery with a charge limit on this machine")
		}
		if err := b.SetChargeLimit(ctx, e.ChargeLimit); err != nil {
			return err
		}
	}
	var change func(*energyPref) error
	if len(args) > 0 {
		change = func(e *energyPref) error { return e.set(args) }
	}
	e, err := changePref(ctx, env, "energy", defEnergy, change)
	if err != nil {
		return err
	}
	w := table(env.out())
	if b, ok := find[batteryReader](env); ok {
		if s, err := b.Battery(ctx); err == nil {
			fmt.Fprintf(w, "battery\t%s\n", batteryLine(s))
			if s.Cycles > 0 {
				fmt.Fprintf(w, "health\t%d%%, %d cycles\n", s.Health, s.Cycles)
			}
			if s.Limit > 0 {
				fmt.Fprintf(w, "charges to\t%d%%\n", s.Limit)
			}
			if s.VoltageMV > 0 || s.SystemW > 0 {
				var parts []string
				if s.VoltageMV > 0 {
					parts = append(parts, fmt.Sprintf("%+.1f W (%.2f V, %d mA)", s.PowerW, float64(s.VoltageMV)/1000, s.CurrentMA))
				}
				if s.SystemW > 0 {
					parts = append(parts, fmt.Sprintf("system %.1f W", s.SystemW))
				}
				fmt.Fprintf(w, "power\t%s\n", strings.Join(parts, ", "))
			}
		}
	}
	fmt.Fprintf(w, "on battery\tmode %s, screen off %s\n", e.BatteryMode, minutes(e.Battery))
	fmt.Fprintf(w, "on the charger\tmode %s, screen off %s\n", e.ChargerMode, minutes(e.Charger))
	fmt.Fprintf(w, "closing the lid\t%s\n", e.Lid)
	return w.Flush()
}

func minutes(n int) string {
	if n == 0 {
		return "never"
	}
	return fmt.Sprintf("after %d min", n)
}

func batteryLine(b smc.Battery) string {
	s := fmt.Sprintf("%d%%", b.Percent)
	left := ""
	if b.Minutes > 0 {
		left = fmt.Sprintf(", %d:%02d h ", b.Minutes/60, b.Minutes%60)
	}
	switch {
	case b.Charging:
		s += ", charging"
		if left != "" {
			s += left + "until full"
		}
	case b.External:
		s += ", charger connected, not charging"
	default:
		s += ", on battery"
		if left != "" {
			s += left + "left"
		}
	}
	return s
}

// FormatBatteryTray formats battery telemetry for the desktop tray: percent,
// charging/AC indicator, time remaining, and an 80% charge limit badge when
// active. If chargeLimit is 0, bat.Limit is consulted as a fallback.
func FormatBatteryTray(bat *smc.Battery, chargeLimit int) string {
	return formatBatteryTray(bat, chargeLimit, 0)
}

func formatBatteryTray(bat *smc.Battery, chargeLimit int, watts float64) string {
	if bat == nil {
		return ""
	}
	var parts []string
	pct := fmt.Sprintf("%d%%", bat.Percent)
	w := watts
	if w < 0 {
		w = -w
	}
	switch {
	case bat.Charging:
		if w > 0 {
			parts = append(parts, fmt.Sprintf("%s +%.1fW", pct, w))
		} else {
			parts = append(parts, pct+"+")
		}
	case bat.External:
		if w > 0 {
			parts = append(parts, fmt.Sprintf("%s AC %.1fW", pct, w))
		} else {
			parts = append(parts, pct+" AC")
		}
	default:
		if w > 0 {
			parts = append(parts, fmt.Sprintf("%s -%.1fW", pct, w))
		} else {
			parts = append(parts, pct)
		}
	}
	if bat.Minutes > 0 {
		parts = append(parts, fmt.Sprintf("%d:%02d", bat.Minutes/60, bat.Minutes%60))
	}
	limit := chargeLimit
	if limit == 0 {
		limit = bat.Limit
	}
	if limit > 0 && limit < 100 {
		parts = append(parts, fmt.Sprintf("[%d%%]", limit))
	}
	return strings.Join(parts, " ")
}

func caffeinate(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var done <-chan time.Time
	if len(args) > 0 {
		n, err := strconv.ParseFloat(args[0], 64)
		if err != nil || n <= 0 || len(args) > 1 {
			return errors.New("usage: caffeinate [MINUTES]")
		}
		t := time.NewTimer(time.Duration(n * float64(time.Minute)))
		defer t.Stop()
		done = t.C
	}
	awake.Add(1)
	defer awake.Add(-1)
	fmt.Fprintln(env.out(), "the screen stays on; ^C ends it")
	var intr <-chan struct{}
	if env.TTY != nil && env.Out == nil {
		intr = env.TTY.Interrupts()
	}
	select {
	case <-ctx.Done():
	case <-done:
	case <-intr:
	}
	return nil
}
