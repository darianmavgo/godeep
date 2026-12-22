package sh

import (
	"context"
	"testing"
	"time"

	"godeep/drivers/apple/cpufreq"
	"godeep/drivers/apple/smc"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
)

func TestEnergyFormatBatteryTray(t *testing.T) {
	if got := FormatBatteryTray(nil, 80); got != "" {
		t.Fatalf("nil battery = %q, want empty", got)
	}
	cases := []struct {
		name  string
		bat   smc.Battery
		limit int
		watts float64
		want  string
	}{
		{
			name:  "discharging with time",
			bat:   smc.Battery{Percent: 72, Minutes: 190},
			limit: 0,
			want:  "72% 3:10",
		},
		{
			name:  "discharging with 80 limit badge",
			bat:   smc.Battery{Percent: 72, Minutes: 190},
			limit: 80,
			want:  "72% 3:10 [80%]",
		},
		{
			name:  "charging with time and 80 limit from smc",
			bat:   smc.Battery{Percent: 64, Charging: true, External: true, Minutes: 45, Limit: 80},
			limit: 0,
			want:  "64%+ 0:45 [80%]",
		},
		{
			name:  "external AC held at 80 limit",
			bat:   smc.Battery{Percent: 80, External: true, Limit: 80},
			limit: 80,
			want:  "80% AC [80%]",
		},
		{
			name:  "explicit 100 overrides smc limit",
			bat:   smc.Battery{Percent: 95, Charging: true, External: true, Limit: 80},
			limit: 100,
			want:  "95%+",
		},
		{
			name:  "charging with wattage",
			bat:   smc.Battery{Percent: 55, Charging: true, External: true, Minutes: 65},
			limit: 80,
			watts: 32.5,
			want:  "55% +32.5W 1:05 [80%]",
		},
		{
			name:  "discharging with wattage",
			bat:   smc.Battery{Percent: 48, Minutes: 120},
			limit: 0,
			watts: -11.4,
			want:  "48% -11.4W 2:00",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			if tc.watts != 0 {
				got = formatBatteryTray(&tc.bat, tc.limit, tc.watts)
			} else {
				got = FormatBatteryTray(&tc.bat, tc.limit)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

type sleepPanelRecorder struct {
	nits       int
	panelPower bool
	blCalls    []int
	pwrCalls   []bool
}

func (r *sleepPanelRecorder) Brightness() int { return r.nits }

func (r *sleepPanelRecorder) SetBrightness(_ context.Context, nits int) (int, error) {
	r.blCalls = append(r.blCalls, nits)
	r.nits = nits
	return nits, nil
}

func (r *sleepPanelRecorder) SetPanelPower(_ context.Context, on bool) error {
	r.pwrCalls = append(r.pwrCalls, on)
	r.panelPower = on
	return nil
}

func init() {
	dev.Register(dev.Driver{
		Compatible: "energytest,svc",
		Run: func(ctx context.Context, d *dev.Device) error {
			d.Ready(d.Config)
			<-ctx.Done()
			return nil
		},
	})
}

func TestEnergySleepAndWakeRestore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cpu := &cpufreq.CPUFreq{}
	if err := cpu.SetPowerMode(cpufreq.High); err != nil {
		t.Fatal(err)
	}
	panel := &sleepPanelRecorder{nits: 240, panelPower: true}

	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	mgr.Start(ctx, []dev.Node{
		{Name: "cpufreq-energy-test", Compatible: "energytest,svc", Config: cpu},
		{Name: "panel-energy-test", Compatible: "energytest,svc", Config: panel},
	})
	if _, err := mgr.Get(ctx, "cpufreq-energy-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Get(ctx, "panel-energy-test"); err != nil {
		t.Fatal(err)
	}

	env := Env{Dev: mgr}
	st := &powerState{pref: energyPref{Battery: 5, Charger: 10, Lid: "sleep", BatteryMode: "auto", ChargerMode: "high"}}

	enterSleep(ctx, env, st)
	if cpu.PowerMode() != cpufreq.Low {
		t.Fatalf("during sleep cpufreq = %q, want %q", cpu.PowerMode(), cpufreq.Low)
	}
	if st.prevMode != cpufreq.High {
		t.Fatalf("saved prevMode = %q, want %q", st.prevMode, cpufreq.High)
	}
	if panel.nits != 0 {
		t.Fatalf("during sleep nits = %d, want 0", panel.nits)
	}
	if panel.panelPower || !st.panelOff {
		t.Fatalf("during sleep panelPower=%v panelOff=%v, want false/true", panel.panelPower, st.panelOff)
	}

	leaveSleep(ctx, env, st, true)
	if cpu.PowerMode() != cpufreq.High {
		t.Fatalf("after wake cpufreq = %q, want %q", cpu.PowerMode(), cpufreq.High)
	}
	if !panel.panelPower || st.panelOff {
		t.Fatalf("after wake panelPower=%v panelOff=%v, want true/false", panel.panelPower, st.panelOff)
	}
	if panel.nits != 240 {
		t.Fatalf("after wake nits = %d, want 240", panel.nits)
	}
}

func TestEnergyWakeRestoresDefaultNitsWhenInitialUnknown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Before any manual brightness change, dcp0's Brightness() can return 0
	// ("unknown"). Sleeping and waking must restore defaultWakeNits instead of
	// leaving the panel stuck dark at 0/1 nit.
	panel := &sleepPanelRecorder{nits: 0, panelPower: true}
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	mgr.Start(ctx, []dev.Node{
		{Name: "panel-unknown-nits-test", Compatible: "energytest,svc", Config: panel},
	})
	if _, err := mgr.Get(ctx, "panel-unknown-nits-test"); err != nil {
		t.Fatal(err)
	}

	env := Env{Dev: mgr}
	st := &powerState{pref: defEnergy}

	enterSleep(ctx, env, st)
	if st.nits != defaultWakeNits {
		t.Fatalf("saved wake nits = %d, want %d", st.nits, defaultWakeNits)
	}
	leaveSleep(ctx, env, st, true)
	if panel.nits != defaultWakeNits {
		t.Fatalf("after wake panel.nits = %d, want %d", panel.nits, defaultWakeNits)
	}
}

func TestHandleSMCEventPowerTapAndLidWake(t *testing.T) {
	var in lastInput
	in.set(time.Minute)
	p := &powerState{pref: defEnergy, stage: lit}
	t0 := time.Now()

	// Short Touch ID / power button tap while lit requests light sleep (never shutdown).
	if wake := handleSMCEvent(t0, smc.DecodeEvent(0x72010601), p, &in); wake {
		t.Fatal("press while lit should wait for release to distinguish tap vs hold")
	}
	if wake := handleSMCEvent(t0.Add(150*time.Millisecond), smc.DecodeEvent(0x72010600), p, &in); !wake || !in.sleep.Load() {
		t.Fatalf("short release while lit: wake=%v sleep=%v, want true/true", wake, in.sleep.Load())
	}
	in.sleep.Store(false)

	// Long hold (>= powerTapMax) does not toggle light sleep (belongs to board shutdown hold).
	_ = handleSMCEvent(t0, smc.DecodeEvent(0x72010601), p, &in)
	if wake := handleSMCEvent(t0.Add(2*time.Second), smc.DecodeEvent(0x72010600), p, &in); wake || in.sleep.Load() {
		t.Fatalf("long hold release: wake=%v sleep=%v, want false/false", wake, in.sleep.Load())
	}

	// While asleep (dark), pressing power wakes immediately and releasing does not re-sleep.
	p.stage = dark
	p.asked = t0
	in.asleep.Store(true)
	if wake := handleSMCEvent(t0, smc.DecodeEvent(0x72010601), p, &in); !wake || !p.asked.IsZero() {
		t.Fatalf("press while dark: wake=%v asked=%v, want true/zero", wake, p.asked)
	}
	p.stage = lit
	in.asleep.Store(false)
	if wake := handleSMCEvent(t0.Add(120*time.Millisecond), smc.DecodeEvent(0x72010600), p, &in); wake || in.sleep.Load() {
		t.Fatalf("release of wake press must not re-sleep: wake=%v sleep=%v", wake, in.sleep.Load())
	}

	// Lid open clears explicit sleep request and refreshes last input time.
	p.stage = dark
	p.asked = t0
	in.set(10 * time.Minute)
	if wake := handleSMCEvent(t0, smc.DecodeEvent(0x72030001), p, &in); !wake || !p.asked.IsZero() {
		t.Fatalf("lid open: wake=%v asked=%v, want true/zero", wake, p.asked)
	}
	if time.Since(in.time()) > time.Second {
		t.Fatalf("lid open did not refresh input time: %v ago", time.Since(in.time()))
	}
}
