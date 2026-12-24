package mode

import (
	"strings"
	"testing"
)

// Every setting that Gomium doesn't fully use says in gomium162.txt what
// Gomium does instead, and nothing there is of a setting that is gone or used.
func TestGomium162(t *testing.T) {
	for _, k := range Builtin().Keys {
		if _, ok := k.Today(); !ok && k.Used != "used" {
			t.Errorf("%s is %q: say in gomium162.txt what Gomium does", k.Name, k.Used)
		} else if ok && k.Used == "used" {
			t.Errorf("%s is used: take it out of gomium162.txt", k.Name)
		}
	}
	for name, today := range todays() {
		if _, ok := Builtin().Key(name); !ok && !strings.HasSuffix(name, ".*") {
			t.Errorf("gomium162.txt: no setting %s", name)
		}
		if today.Gomium == "" {
			t.Errorf("gomium162.txt: %s says nothing", name)
		}
	}
}
