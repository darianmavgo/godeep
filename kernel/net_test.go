package kernel

import (
	"context"

	"testing"
	"time"

	"godeep/kernel/dev"

	"godeep/kernel/proc"
)

func TestFindNICGivesUp(t *testing.T) {
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, nil)
	if _, _, err := findNIC(ctx, mgr, 100*time.Millisecond); err == nil {
		t.Fatal("found a NIC on a board without one")
	}
}
