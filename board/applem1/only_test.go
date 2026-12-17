package applem1

import (
	"testing"

	"godeep/kernel/dev"
)

func TestOnlyMatch(t *testing.T) {
	words := []string{"pmp", "nvme", ""}
	for _, c := range []struct {
		n    dev.Node
		want bool
	}{
		{dev.Node{Name: "pmp", Compatible: "apple,t6000-pmp"}, true},
		{dev.Node{Name: "nvme0", Compatible: "apple,nvme-ans2"}, true},
		{dev.Node{Name: "watchdog@2922b0000", Compatible: "apple,wdt"}, true},
		{dev.Node{Name: "gpu0", Compatible: "apple,agx-g13s"}, false},
	} {
		if got := onlyMatch(c.n, words); got != c.want {
			t.Errorf("%s: %v", c.n.Name, got)
		}
	}
}
