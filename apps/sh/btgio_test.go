package sh

import (
	"testing"

	"godeep/net/bluetooth"
)

func TestBTFilterAndSortNearby(t *testing.T) {
	addr := func(s string) bluetooth.Addr {
		a, err := bluetooth.ParseAddr(s)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	bonded := map[string]bool{"D9:DB:FC:07:93:16": true}
	raw := []*bluetooth.Adv{
		{Addr: addr("D9:DB:FC:07:93:16"), Name: "MX Master 3S", RSSI: -40, Connectable: true, Appearance: 0x03c2},
		{Addr: addr("AA:BB:CC:DD:EE:01"), Name: "", RSSI: -35, Connectable: false},
		{Addr: addr("AA:BB:CC:DD:EE:02"), Name: "Phone", RSSI: -50, Connectable: true},
		{Addr: addr("AA:BB:CC:DD:EE:03"), Name: "Keychron K2", RSSI: -65, Connectable: true, Appearance: 0x03c1},
		{Addr: addr("AA:BB:CC:DD:EE:04"), Name: "", RSSI: -55, Connectable: true, Appearance: 0x03c2},
	}

	vis, hidden := btFilterAndSortNearby(raw, bonded, false)
	if hidden != 1 {
		t.Fatalf("hidden = %d, want 1", hidden)
	}
	if len(vis) != 3 {
		t.Fatalf("len(vis) = %d, want 3", len(vis))
	}
	if vis[0].Name != "Keychron K2" {
		t.Errorf("first device = %q, want named HID Keychron K2", vis[0].Name)
	}
	if vis[1].Name != "Phone" {
		t.Errorf("second device = %q, want named Phone", vis[1].Name)
	}
	if vis[2].Addr.String() != "AA:BB:CC:DD:EE:04" {
		t.Errorf("third device = %s, want unnamed HID", vis[2].Addr)
	}

	allVis, hiddenAll := btFilterAndSortNearby(raw, bonded, true)
	if hiddenAll != 0 || len(allVis) != 4 {
		t.Fatalf("showUnnamed=true: len=%d hidden=%d, want 4, 0", len(allVis), hiddenAll)
	}
}
