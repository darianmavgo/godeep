package netslot

import "testing"

func TestParseAliases(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Slot
		ok   bool
	}{
		{"1", Slot1, true},
		{"slot-1", Slot1, true},
		{"BOOTGODEEP1", Slot1, true},
		{"a", Slot1, true},
		{"2", Slot2, true},
		{"slot2", Slot2, true},
		{"bootgodeep2", Slot2, true},
		{"b", Slot2, true},
		{"omarchy", "", false},
		{"macos", "", false},
		{"latest", "", false},
	} {
		got, ok := Parse(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Parse(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestOtherAndPaths(t *testing.T) {
	if Other(Slot1) != Slot2 || Other(Slot2) != Slot1 {
		t.Fatal("Other")
	}
	if Label(Slot1) != "BOOTGODEEP1" || Label(Slot2) != "BOOTGODEEP2" {
		t.Fatal(Label(Slot1), Label(Slot2))
	}
	want := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee;godeep/Image.gz;-;-"
	if got := BootSpec("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"); got != want {
		t.Fatalf("BootSpec = %q", got)
	}
	if got, ok := ParseActive([]byte("2\n")); !ok || got != Slot2 {
		t.Fatalf("ParseActive: %q %v", got, ok)
	}
}
