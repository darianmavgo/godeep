package initd

import "testing"

func TestConsoleDesktop(t *testing.T) {
	if !consoleDesktop("") || !consoleDesktop("godeep.smp") {
		t.Fatal("desktop should start unless godeep.nodesktop is set")
	}
	if consoleDesktop("godeep.nodesktop") || consoleDesktop("godeep.native godeep.nodesktop") {
		t.Fatal("godeep.nodesktop should leave the console shell up")
	}
}
