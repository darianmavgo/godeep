package computer

import (
	"runtime"
	"testing"
)

// Windows is asked itself; what it says is up to who uses it.
func TestColor(t *testing.T) {
	if _, ok := Color("red"); ok {
		t.Error("red is no colour of a system")
	}
	link, ok := Color("linktext")
	if ok != (runtime.GOOS == "windows") || link > 0xffffff {
		t.Errorf("linktext: %06x, %v", link, ok)
	}
	visited, _ := Color("visitedtext")
	if visited != link {
		t.Errorf("visitedtext %06x, linktext %06x", visited, link)
	}
}
