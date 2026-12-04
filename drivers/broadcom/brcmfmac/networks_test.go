package brcmfmac

import "testing"

func TestNetworksRoundTrip(t *testing.T) {
	ns := MergeNetwork(nil, Network{SSID: "home", Passphrase: "correct horse"})
	ns = MergeNetwork(ns, Network{SSID: "cafe"})
	ns = MergeNetwork(ns, Network{SSID: "home", Passphrase: "battery staple"}) // replaces
	data, err := EncodeNetworks(ns)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeNetworks(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].SSID != "cafe" || got[1].SSID != "home" || got[1].Passphrase != "battery staple" {
		t.Fatalf("got %+v", got)
	}
	for _, bad := range []string{`{"networks":[{"ssid":""}]}`, `{"networks":[{"ssid":"x","passphrase":"short"}]}`, `{`} {
		if _, err := DecodeNetworks([]byte(bad)); err == nil {
			t.Errorf("%s decoded", bad)
		}
	}
}

func TestPickNetwork(t *testing.T) {
	saved := []Network{{SSID: "a"}, {SSID: "b"}, {SSID: "c"}}
	seen := []BSS{{SSID: "b", RSSI: -70}, {SSID: "x", RSSI: -20}, {SSID: "c", RSSI: -50}, {SSID: "b", RSSI: -40}}
	if n, ok := PickNetwork(saved, seen); !ok || n.SSID != "b" {
		t.Fatalf("picked %q %v, want b (strongest saved)", n.SSID, ok)
	}
	if _, ok := PickNetwork(saved, []BSS{{SSID: "x"}}); ok {
		t.Fatal("picked a network that isn't saved")
	}
}
