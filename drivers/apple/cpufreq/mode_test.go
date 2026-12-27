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

func TestTargetLevel(t *testing.T) {
	c := Cluster{
		Name: "P",
		Steps: []Step{
			{Level: 1, Hz: 600e6},
			{Level: 7, Hz: 1980e6},
			{Level: 12, Hz: 3036e6},
		},
	}
	if got := targetLevel(c, 7, false, true); got != 1 {
		t.Errorf("low mode: got level %d, want 1 (600 MHz)", got)
	}
	if got := targetLevel(c, 7, false, false); got != 1 {
		t.Errorf("auto idle: got level %d, want 1 (600 MHz)", got)
	}
	if got := targetLevel(c, 7, true, false); got != 12 {
		t.Errorf("fast: got level %d, want 12 (3.04 GHz)", got)
	}
}

func TestWantFastMemory(t *testing.T) {
	clusters := []Cluster{{Name: "E"}, {Name: "P"}, {Name: "P"}}
	if wantFastMemory(clusters, []bool{false, false, false}) {
		t.Error("all idle should not request fast memory")
	}
	if wantFastMemory(clusters, []bool{true, false, false}) {
		t.Error("E-cluster alone should not pull memory/fabric to fast")
	}
	if !wantFastMemory(clusters, []bool{false, true, false}) {
		t.Error("busy P-cluster should request fast memory")
	}
}
