package bootslot

import "testing"

func TestRingNextAndParse(t *testing.T) {
	if got := Next(SlotA); got != SlotB {
		t.Fatalf("Next(SlotA) = %q, want %q", got, SlotB)
	}
	if got := Next(SlotB); got != SlotA {
		t.Fatalf("Next(SlotB) = %q, want %q", got, SlotA)
	}
	if got := Next(""); got != SlotA {
		t.Fatalf("Next(\"\") = %q, want %q", got, SlotA)
	}
	for _, tc := range []struct {
		in   string
		want Slot
		ok   bool
	}{
		{"a", SlotA, true},
		{"slot-a", SlotA, true},
		{"SLOT-B", SlotB, true},
		{" b ", SlotB, true},
		{"latest", "", false},
	} {
		got, ok := ParseSlot(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseSlot(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBootArgsAndPaths(t *testing.T) {
	if got := BootSlotFromArgs("godeep.debug godeep.slot=b"); got != SlotB {
		t.Fatalf("BootSlotFromArgs = %q, want b", got)
	}
	if got := WithSlotArg("godeep.slot=a godeep.quiet", SlotB); got != "godeep.quiet godeep.slot=b" {
		t.Fatalf("WithSlotArg = %q", got)
	}
	spec := BootSpec("12345678-1234-1234-1234-1234567890ab", SlotB)
	want := "12345678-1234-1234-1234-1234567890ab;godeep/slot-b/Image.gz;godeep/slot-b/board.dtb;-"
	if spec != want {
		t.Fatalf("BootSpec = %q, want %q", spec, want)
	}
	if SlotLoader(SlotA) != "godeep/slot-a.bin" {
		t.Fatalf("SlotLoader(a) = %q", SlotLoader(SlotA))
	}
}
