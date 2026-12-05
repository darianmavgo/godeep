package smc

import "testing"

func TestPowerStatusRemembers(t *testing.T) {
	s := &SMC{}
	if _, _, _, ok := s.PowerStatus(); ok {
		t.Fatal("empty cache reported a battery")
	}
	s.notePower(0, 1, 0, false, true, false)
	if _, _, _, ok := s.PowerStatus(); ok {
		t.Fatal("charger alone is not a battery reading")
	}
	s.notePower(12, 0, 1, true, false, true)
	pct, charging, lid, ok := s.PowerStatus()
	if !ok || pct != 12 || !charging || !lid {
		t.Fatalf("percent %d charging %v lid %v ok %v", pct, charging, lid, ok)
	}
}
