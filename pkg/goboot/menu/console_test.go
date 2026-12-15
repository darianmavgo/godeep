package menu

import (
	"strings"
	"testing"
)

func TestVisibleConsoleOmarchyOnly(t *testing.T) {
	in := "root=UUID=abc rw quiet splash loglevel=0 systemd.show_status=false plymouth.ignore-serial-consoles rd.luks.name=x=root"
	got := VisibleConsole(in)
	for _, drop := range []string{"quiet", "splash", "loglevel=0"} {
		if strings.Contains(" "+got+" ", " "+drop+" ") {
			t.Fatalf("kept %s in %q", drop, got)
		}
	}
	if !strings.HasSuffix(got, "console=tty0 loglevel=7") {
		t.Fatalf("console not at the end: %q", got)
	}
	if !strings.Contains(got, "root=UUID=abc rw") || !strings.Contains(got, "rd.luks.name=x=root") || !strings.Contains(got, "systemd.show_status=false") {
		t.Fatalf("lost the rest of the line: %q", got)
	}
	again := VisibleConsole(got)
	if again != got {
		t.Fatalf("not stable: %q", again)
	}
	if VisibleConsole("") != "console=tty0 loglevel=7" {
		t.Fatal(VisibleConsole(""))
	}
}
