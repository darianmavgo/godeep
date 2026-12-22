package sh

import (
	"context"
	"testing"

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
