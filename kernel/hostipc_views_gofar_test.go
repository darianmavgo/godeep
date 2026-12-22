package kernel

import (
	"context"
	"os"
	"testing"
)

func TestRunWebShowcase(t *testing.T) {
	notice, err := RunWebShowcase(context.Background())
	if err != nil {
		t.Fatalf("RunWebShowcase: %v", err)
	}
	if notice.Width != 800 || notice.Height <= 0 {
		t.Fatalf("unexpected frame size %dx%d", notice.Width, notice.Height)
	}
	if notice.Seq == 0 || notice.Path == "" {
		t.Fatalf("invalid FrameNotice: %+v", notice)
	}
	if _, err := os.Stat(notice.Path); err != nil {
		t.Fatalf("surface file missing at %q: %v", notice.Path, err)
	}
}
