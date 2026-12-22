package cpufreq

import "testing"

func TestChoose(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		mode     string
		gov, hot bool
		forced   *bool
		want     bool
	}{
		{Automatic, true, false, nil, true}, {Automatic, false, false, nil, false},
		{Low, true, false, nil, false}, {High, false, false, nil, true}, {High, true, true, nil, false},
		{Low, false, false, &yes, true}, {High, true, false, &no, false}, {High, true, true, &yes, false},
	} {
		if got := choose(c.mode, c.gov, c.hot, c.forced); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	f := &CPUFreq{}
	if f.PowerMode() != Automatic || f.SetPowerMode("turbo") == nil || f.SetPowerMode(Low) != nil || f.PowerMode() != Low {
		t.Error("SetPowerMode")
	}
}
