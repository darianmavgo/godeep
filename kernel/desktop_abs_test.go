package kernel

import (
	"testing"

	"godeep/kernel/input"
	"godeep/pkg/gooutside"
)

func TestDesktopAbsMaxMatchesInput(t *testing.T) {
	if gooutside.DesktopAbsMax != input.AbsMax {
		t.Fatalf("gooutside.DesktopAbsMax = %d, input.AbsMax = %d", gooutside.DesktopAbsMax, input.AbsMax)
	}
}
