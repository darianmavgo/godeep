package sh

import (
	"runtime/metrics"
	"testing"
	"time"

	"godeep/kernel/wm"
	"godeep/net/bluetooth"
)

func TestFormatTray(t *testing.T) {
	st := formatTray(trayFacts{
		Commit: "66d9ae6", BootSlot: "a",
		CPUPercent: 37, CPUOK: true,
		Goroutines: 12, GoroutinesOK: true,
		Heap: 100 << 20, HeapOK: true,
		Total: 200 << 20, TotalOK: true,
		GOMAXPROCS: 8,
		GCCycles:   3, GCCyclesOK: true,
		Cores: []int{100, 0},
		WiFi:  &wifiFacts{Booted: true, State: "link down"},
		BT:    &btFacts{State: "ready", Conns: []btConnFact{{Name: "Mouse", Battery: 80}}, Devs: []bluetooth.DeviceSnap{{Addr: "01", Name: "Mouse", Connected: true, Battery: 80}}},
		Bat:   &batFacts{Percent: 10, OK: true},
	})
	want := []struct {
		id, label string
		alert     bool
	}{
		{wm.PillCPU, "CPU 37%", false},
		{"commit", "a:66d9ae6", false},
		{wm.PillBluetooth, "BT", false},
		{wm.PillWiFi, "Wi-Fi down", true},
		{wm.PillBattery, "Bat 10%", true},
	}
	if len(st.Pills) != len(want) {
		t.Fatalf("pills %+v", st.Pills)
	}
	for i, w := range want {
		if st.Pills[i].ID != w.id || st.Pills[i].Label != w.label || st.Pills[i].Alert != w.alert {
			t.Fatalf("pill %d %+v, want %+v", i, st.Pills[i], w)
		}
	}
	if _, ok := st.Detail[wm.PillMemory]; ok {
		t.Fatalf("memory pill should not be in tray: %v", st.Detail[wm.PillMemory])
	}
	if st.Detail["commit"][0] != "commit\t66d9ae6" || st.Detail["commit"][1] != "slot\tslot-a" {
		t.Fatalf("commit %v", st.Detail["commit"])
	}
	wifi := st.Detail[wm.PillWiFi]
	if wifi[len(wifi)-1] != "Wi-Fi Settings…" {
		t.Fatalf("wifi lines %v", wifi)
	}
	if st.Detail[wm.PillBluetooth][0] != "▸ Mouse\t80%, connected" {
		t.Fatalf("bt %v", st.Detail[wm.PillBluetooth])
	}
	cpu := st.Detail[wm.PillCPU]
	if cpu[0] != "GOMAXPROCS\t8" {
		t.Fatalf("cpu %v", cpu)
	}
}

func TestFormatTrayOmitsAbsent(t *testing.T) {
	st := formatTray(trayFacts{Goroutines: 4, GoroutinesOK: true})
	if len(st.Pills) != 1 || st.Pills[0].Label != "CPU 4g" {
		t.Fatalf("%+v", st.Pills)
	}
	if _, ok := st.Detail[wm.PillWiFi]; ok {
		t.Fatal("wifi detail without a radio")
	}
	off := formatTray(trayFacts{WiFi: &wifiFacts{}})
	if len(off.Pills) != 1 || off.Pills[0].Label != "Wi-Fi off" || off.Pills[0].Alert {
		t.Fatalf("off %+v", off.Pills)
	}
	up := formatTray(trayFacts{WiFi: &wifiFacts{Booted: true, LinkUp: true, Associated: true, SSID: "home"}})
	if up.Pills[0].Label != "home" || up.Pills[0].Alert {
		t.Fatalf("ssid %+v", up.Pills[0])
	}
	ch := formatTray(trayFacts{Bat: &batFacts{Percent: 40, Charging: true, OK: true}})
	if ch.Pills[0].Label != "Bat 40%+" || ch.Pills[0].Alert {
		t.Fatalf("charge %+v", ch.Pills[0])
	}
}

func TestApplySamplesSkipsBad(t *testing.T) {
	var f trayFacts
	applySamples([]metrics.Sample{
		{Name: metricGoroutines},
		{Name: metricHeap},
		{Name: metricLatency},
		{Name: metricUserCPU},
	}, &f)
	if f.GoroutinesOK || f.HeapOK || f.LatOK || f.UserOK {
		t.Fatalf("bad samples were kept: %+v", f)
	}
	st := formatTray(f)
	if len(st.Pills) != 0 {
		t.Fatalf("pills from bad metrics: %+v", st.Pills)
	}
}

func TestRuntimeMetricsReadable(t *testing.T) {
	var f trayFacts
	applySamples(readMetricSamples(), &f)
	if !f.GoroutinesOK || !f.HeapOK || !f.TotalOK {
		t.Fatalf("runtime metrics did not read: goroutines %v heap %v total %v", f.GoroutinesOK, f.HeapOK, f.TotalOK)
	}
}

func TestCoreBusy(t *testing.T) {
	el := time.Second
	avg, cores, ok := coreBusy(
		[]time.Duration{0, 0, 0},
		[]time.Duration{0, 500 * time.Millisecond, time.Second},
		el,
	)
	if !ok {
		t.Fatal("not ok")
	}
	if len(cores) != 3 || cores[0] != 100 || cores[1] != 50 || cores[2] != 0 {
		t.Fatalf("cores %v", cores)
	}
	if avg < 49 || avg > 51 {
		t.Fatalf("avg %v", avg)
	}
	if _, _, ok := coreBusy(nil, nil, el); ok {
		t.Fatal("empty sample accepted")
	}
}

// TestIconLabels: with a Nerd Font the tray labels are icons and numbers.
func TestIconLabels(t *testing.T) {
	f := trayFacts{
		Commit: "66d9ae6", BootSlot: "a",
		CPUPercent: 12, CPUOK: true, Heap: 3 << 20, HeapOK: true,
		WiFi: &wifiFacts{Booted: true, LinkUp: true, Associated: true, SSID: "home"},
		BT:   &btFacts{State: "ready", Conns: []btConnFact{{Name: "MX Master 3S", Battery: 75}}},
		Bat:  &batFacts{Percent: 47, OK: true},
	}
	st := formatTray(f)
	addSessionPills(&st, playSnap{Volume: 71}, time.Date(2026, 12, 22, 10, 12, 0, 0, time.UTC))
	iconLabels(&st, f)
	want := map[string]string{
		wm.PillCPU: icCPU + " 12%", "commit": "a:66d9ae6",
		wm.PillBluetooth: icBTConn, wm.PillVolume: icVolHigh,
		wm.PillWiFi: icWiFi, wm.PillBattery: "47% \U000F007E",
	}
	wantOrder := []string{wm.PillCPU, "commit", wm.PillBluetooth, wm.PillVolume, wm.PillWiFi, wm.PillBattery}
	if len(st.Pills) != len(wantOrder) {
		t.Fatalf("pills %+v", st.Pills)
	}
	for i, p := range st.Pills {
		if p.ID != wantOrder[i] {
			t.Errorf("order[%d] = %s, want %s", i, p.ID, wantOrder[i])
		}
		if p.Label != want[p.ID] {
			t.Errorf("%s: %q, want %q", p.ID, p.Label, want[p.ID])
		}
	}
	for pct, want := range map[int]string{0: "\U000F007A", 14: "\U000F007A", 15: "\U000F007B", 94: "\U000F0082", 95: icBatFull, 100: icBatFull} {
		if got := batIcon(pct, false); got != want {
			t.Errorf("batIcon(%d) = %U, want %U", pct, []rune(got), []rune(want))
		}
	}
	if batIcon(50, true) != icBatCharge {
		t.Error("charging")
	}
}
