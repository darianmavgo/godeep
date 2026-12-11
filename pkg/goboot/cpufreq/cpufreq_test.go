package cpufreq

import "testing"

func TestPStateField(t *testing.T) {
	v := withPState(0xdead0000_00000003, 7)
	if PState(v) != 7 || (v>>12)&0xf != 7 || v&psSet == 0 {
		t.Fatalf("%#x", v)
	}
	if v&^(psDesired1|psDesired2|psSet) != 0xdead0000_00000000 {
		t.Fatalf("other bits changed: %#x", v)
	}
}

func TestTable(t *testing.T) {
	if len(T6000) != 3 || T6000[0].PCluster || !T6000[2].PCluster || T6000[1].Default != 7 {
		t.Fatal("t6000 clusters")
	}
}
