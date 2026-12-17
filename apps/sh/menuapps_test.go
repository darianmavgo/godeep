package sh

import (
	"strings"
	"testing"

	"godeep/kernel/prog"

	_ "godeep/apps/coreutils"
	_ "godeep/apps/gofar"
	_ "godeep/apps/hello"
)

// Every app in the menu is on a line of its own and runs a command that
// exists.
func TestMenuApps(t *testing.T) {
	for _, a := range menuApps {
		if got := findApp(a.name); got == nil || got.label != a.label {
			t.Errorf("%s: another app has its name", a.name)
		}
		i := strings.LastIndex(a.label, "(")
		cmd := strings.TrimSuffix(a.label[i+1:], ")")
		if strings.Contains(cmd, " ") {
			continue // prose, not a command
		}
		if _, ok := builtins[cmd]; ok {
			continue
		}
		found := false
		for _, p := range prog.All() {
			found = found || p.Name == cmd
		}
		if !found && cmd != "sh" {
			t.Errorf("%s: no command %q", a.label, cmd)
		}
	}
}
