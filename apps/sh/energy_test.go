package sh

import (
	"encoding/binary"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"godeep/drivers/apple/smc"
	"godeep/kernel/gpu"
)

func TestScreenStage(t *testing.T) {
	e := defEnergy // 5 minutes on battery, 10 on the charger
	for _, c := range []struct {
		name string
		e    energyPref
		f    powerFacts
		want screenStage
	}{
		{"busy", e, powerFacts{idle: time.Second}, lit},
		{"soon", e, powerFacts{idle: 5*time.Minute - 10*time.Second}, dimmed},
		{"battery", e, powerFacts{idle: 5 * time.Minute}, dark},
		{"charger", e, powerFacts{idle: 5 * time.Minute, charger: true}, lit},
		{"charger later", e, powerFacts{idle: 11 * time.Minute, charger: true}, dark},
		{"never", energyPref{Lid: "sleep"}, powerFacts{idle: 99 * time.Hour}, lit},
		{"caffeinate", e, powerFacts{idle: time.Hour, awake: true}, lit},
		{"a virtual machine", e, powerFacts{idle: time.Hour, window: true}, lit},
		{"lid", e, powerFacts{lid: true}, dark},
		{"lid, caffeinate", e, powerFacts{lid: true, awake: true}, dark},
		{"lid, monitor", e, powerFacts{lid: true, monitor: true}, lit},
		{"lid does nothing", energyPref{Lid: "nothing", Battery: 5}, powerFacts{lid: true}, lit},
	} {
		if got := c.e.stage(c.f); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	e.BatteryMode, e.ChargerMode = "low", "high"
	if a, b, c := e.mode(false, lit), e.mode(true, lit), e.mode(true, dark); a != "low" || b != "high" || c != "low" {
		t.Errorf("modes %s %s %s", a, b, c)
	}
}

func TestShouldLidShutdown(t *testing.T) {
	t0 := time.Unix(10000, 0)
	cases := []struct {
		name string
		now  time.Time
		f    lidSafetyFacts
		want bool
	}{
		{
			name: "open lid never shuts down",
			now:  t0.Add(time.Hour),
			f:    lidSafetyFacts{lid: false, lidPref: "sleep", closedAt: t0, tempC: 90, hasBattery: true, batteryPct: 2},
			want: false,
		},
		{
			name: "lid pref nothing never shuts down",
			now:  t0.Add(time.Hour),
			f:    lidSafetyFacts{lid: true, lidPref: "nothing", closedAt: t0, tempC: 90, hasBattery: true, batteryPct: 2},
			want: false,
		},
		{
			name: "external monitor clamshell never shuts down",
			now:  t0.Add(time.Hour),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", monitor: true, closedAt: t0, tempC: 90, hasBattery: true, batteryPct: 2},
			want: false,
		},
		{
			name: "brief close on battery stays in instant-wake sleep",
			now:  t0.Add(5 * time.Minute),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", closedAt: t0, tempC: 45, hasBattery: true, batteryPct: 60},
			want: false,
		},
		{
			name: "prolonged close on battery shuts down after 15m",
			now:  t0.Add(lidBatteryPowerOff),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", closedAt: t0, tempC: 45, hasBattery: true, batteryPct: 60},
			want: true,
		},
		{
			name: "prolonged close on charger stays up when cool",
			now:  t0.Add(2 * time.Hour),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", charger: true, closedAt: t0, tempC: 55, hasBattery: true, batteryPct: 80},
			want: false,
		},
		{
			name: "critical battery while closed shuts down immediately",
			now:  t0.Add(10 * time.Second),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", closedAt: t0, tempC: 40, hasBattery: true, batteryPct: 5},
			want: true,
		},
		{
			name: "unknown battery pct does not falsely trigger critical battery",
			now:  t0.Add(10 * time.Second),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", closedAt: t0, tempC: 40, hasBattery: false, batteryPct: 0},
			want: false,
		},
		{
			name: "hot on battery while closed shuts down immediately",
			now:  t0.Add(10 * time.Second),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", closedAt: t0, tempC: lidHotBatteryC, hasBattery: true, batteryPct: 80},
			want: true,
		},
		{
			name: "hot on charger while closed shuts down at charger threshold",
			now:  t0.Add(10 * time.Second),
			f:    lidSafetyFacts{lid: true, lidPref: "sleep", charger: true, closedAt: t0, tempC: lidHotChargerC, hasBattery: true, batteryPct: 80},
			want: true,
		},
	}
	for _, tc := range cases {
		reason, got := shouldLidShutdown(tc.now, tc.f)
		if got != tc.want {
			t.Errorf("%s: got (%v, %q), want %v", tc.name, got, reason, tc.want)
		}
	}
}

func TestEnergySet(t *testing.T) {
	for args, want := range map[string]energyPref{
		"limit 80":            {5, 10, "sleep", "auto", "auto", 80},
		"limit off":           {5, 10, "sleep", "auto", "auto", 100},
		"mode low":            {5, 10, "sleep", "low", "low", 0},
		"mode battery low":    {5, 10, "sleep", "low", "auto", 0},
		"screen charger 45":   {5, 45, "sleep", "auto", "auto", 0},
		"screen never":        {0, 0, "sleep", "auto", "auto", 0},
		"lid nothing":         {5, 10, "nothing", "auto", "auto", 0},
		"limit 50":            {},
		"mode turbo":          {},
		"screen desk 5":       {},
		"screen battery soon": {},
		"lid":                 {},
	} {
		e := defEnergy
		err := e.set(strings.Fields(args))
		if (err != nil) != (want == energyPref{}) || err == nil && e != want {
			t.Errorf("battery %s: %+v, %v", args, e, err)
		}
	}
}

func TestDisplaysSet(t *testing.T) {
	for args, want := range map[string]displaysPref{
		"mirror":             {Mode: "mirror", Side: "right", Text: 100},
		"side left":          {Mode: "extend", Side: "left", Text: 100},
		"rotate 90":          {Mode: "extend", Side: "right", Text: 100, Rotate: 90},
		"mode 2560x1440@144": {Mode: "extend", Side: "right", Text: 100, Pick: gpu.Mode{Width: 2560, Height: 1440, Hz: 144}},
		"scale 3":            {Mode: "extend", Side: "right", Text: 100, Scale: 3},
		"text 125%":          {Mode: "extend", Side: "right", Text: 125},
		"rotate 45":          {},
		"side behind":        {},
		"mode big":           {},
		"text 500":           {},
		"upside":             {},
	} {
		d := defDisplays
		err := d.set(strings.Fields(args))
		if err == nil {
			err = d.check()
		}
		if (err != nil) != (want == displaysPref{}) || err == nil && d != want {
			t.Errorf("displays %s: %+v, %v", args, d, err)
		}
	}
	for _, n := range []int{2, 40, 250, 500} {
		if got := nitsAt(brightnessOf(n)); got < n-10 || got > n+10 {
			t.Errorf("%d nits became %d", n, got)
		}
	}
}

func TestMicMath(t *testing.T) {
	if got := mono([]float32{1, 0, 0.5, 0.5, 9}, 2); len(got) != 2 || got[0] != 0.5 || got[1] != 0.5 {
		t.Errorf("mono %v", got)
	}
	tone := func(amp float64) []float32 {
		s := make([]float32, 4800)
		for i := range s {
			s[i] = float32(0.3 + amp*math.Sin(float64(i)/7)) // on a constant part
		}
		return s
	}
	quiet, loud := loudness(tone(0.01)), loudness(tone(0.5))
	if loudness(nil) != 0 || loudness(tone(0)) > 1 || quiet < 15 || quiet > 35 || loud < 80 || loud > 95 {
		t.Errorf("loudness: silence %d, quiet %d, loud %d", loudness(tone(0)), quiet, loud)
	}
	w := wavFile([]float32{0, 1, -2}, 16000)
	if len(w) != 50 || string(w[:4]) != "RIFF" || binary.LittleEndian.Uint32(w[40:]) != 6 || int16(binary.LittleEndian.Uint16(w[48:])) != -32767 {
		t.Errorf("wav % x", w)
	}
	names := []string{builtinMic, "Headset X"}
	m := defMic
	for args, ok := range map[string]bool{"level 150": true, "level 900": false, "mute": true, "input Headset X": true, "input Y": false, "louder": false} {
		v := m
		if err := v.set(strings.Fields(args), names); (err == nil) != ok {
			t.Errorf("mic %s: %v", args, err)
		}
	}
}

func TestSettingsHardwarePanes(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	e := defEnergy
	s := sysState{panel: image.Pt(3024, 1964), nits: 150, dims: true, port: true, mon: image.Pt(2560, 1440),
		modes: []gpu.Mode{{Width: 2560, Height: 1440, Hz: 144}, {Width: 2560, Height: 1440, Hz: 60}, {Width: 1920, Height: 1080, Hz: 60}},
		disp:  defDisplays, energy: e, speeds: true, mic: defMic, mics: []string{builtinMic, "USB Headset"},
		play: playSnap{Volume: 60}, night: defNight, zoom: defZoom, talk: defNarrator,
		bat: &smc.Battery{Percent: 72, Cycles: 481, Health: 81, Minutes: 190, Limit: 100}}
	d, a := settingsDriver(t, env, "displays", s)
	d.shot("settings-displays")
	for _, pane := range []string{"sound", "battery", "accessibility"} {
		d, a = settingsDriver(t, env, pane, s)
		d.shot("settings-" + pane)
	}
	setPref(a, "energy", defEnergy, func(e *energyPref) { e.ChargeLimit = 80 })
	setPref(a, "displays", defDisplays, func(v *displaysPref) { v.Text = 130 })
	d.frame()
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if e := deskPref(ctx, st, "energy", defEnergy); e.ChargeLimit != 80 || e.Battery != 5 {
		t.Errorf("stored %+v", e)
	}
	if v := deskPref(ctx, st, "displays", defDisplays); v.Text != 130 || v.Side != "right" {
		t.Errorf("stored %+v", v)
	}
	if err := (displaysPref{Mode: "extend"}).check(); err == nil {
		t.Error("a monitor without a side")
	}
}
