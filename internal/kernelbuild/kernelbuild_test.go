package kernelbuild

import "testing"

func TestLinkFlags(t *testing.T) {
	b := Boards["applem1"]
	if got, want := b.LinkFlags("", "0123abcd\n"), "-s -w -T 0x10100100000 -R 0x1000 -X godeep/kernel.Commit=0123abcd -fresh="+Fresh; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got, want := b.LinkFlags("-w", ""), "-w -fresh="+Fresh; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if ram, err := b.RAM(); err != nil || ram != 0x10100000000 {
		t.Errorf("RAM = %#x, %v", ram, err)
	}
}

func TestBuildTags(t *testing.T) {
	for extra, want := range map[string]string{"": "tamago", "applem1": "applem1,tamago"} {
		if got := BuildTags(extra); got != want {
			t.Errorf("BuildTags(%q) = %q, want %q", extra, got, want)
		}
	}
}
