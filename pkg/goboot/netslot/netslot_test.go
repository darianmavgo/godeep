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

func TestTryOnceRoundTrip(t *testing.T) {
	in := TryOnce{
		Part:     "GODEEPDATA",
		Image:    TryImageRel,
		BootArgs: "godeep.hwtest=TestDesktop godeep.hwtest.id=desk-42 godeep.hwtest.limit=120",
	}
	raw := FormatTryOnce(in)
	got, ok := ParseTryOnce(raw)
	if !ok {
		t.Fatalf("ParseTryOnce(%q) failed", string(raw))
	}
	if got != in {
		t.Fatalf("ParseTryOnce = %+v, want %+v", got, in)
	}
	slotTry, ok := ParseTryOnce([]byte("slot=2\nbootargs=godeep.verbose\n"))
	if !ok || slotTry.Part != Label2 || slotTry.Image != ImageRel || slotTry.BootArgs != "godeep.verbose" {
		t.Fatalf("slot try_once = %+v, %v", slotTry, ok)
	}
	if _, ok := ParseTryOnce([]byte("# empty\n")); ok {
		t.Fatal("empty try_once should not parse")
	}

	macIn := TryOnce{Entry: "macos"}
	macRaw := FormatTryOnce(macIn)
	macGot, ok := ParseTryOnce(macRaw)
	if !ok || macGot != macIn {
		t.Fatalf("macos try_once = (%+v, %v), raw=%q", macGot, ok, string(macRaw))
	}

	omIn := TryOnce{Entry: "omarchy", BootArgs: "loglevel=7"}
	omRaw := FormatTryOnce(omIn)
	omGot, ok := ParseTryOnce(omRaw)
	if !ok || omGot != omIn {
		t.Fatalf("omarchy try_once = (%+v, %v), raw=%q", omGot, ok, string(omRaw))
	}
}
