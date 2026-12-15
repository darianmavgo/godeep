package netslot

import "testing"

func TestParseAliases(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Slot
		ok   bool
	}{
		{"omarchy", SlotOmarchy, true},
		{"linux", SlotOmarchy, true},
		{"macos", SlotMacOS, true},
		{"mac", SlotMacOS, true},
		{"darwin", SlotMacOS, true},
		{"latest", "", false},
		{"slot-a", "", false},
	} {
		got, ok := Parse(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Parse(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBootSpec(t *testing.T) {
	want := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee;godeep/netslots/macos/Image.gz;-;-"
	if got := BootSpec("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", SlotMacOS); got != want {
		t.Fatalf("BootSpec = %q", got)
	}
}
