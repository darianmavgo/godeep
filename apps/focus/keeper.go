package focus

import (
	"context"
	"time"

	"godeep/pkg/settings"
)

// Serve keeps the host's site block in step with the database until ctx is
// cancelled. It does not clear the hosts file on the way out: a block that
// has time left must still be there after godeep exits, and the next start
// clears it once the end time has passed.
func Serve(ctx context.Context, open func(context.Context) (*settings.Store, error), logf func(string, ...any)) {
	if open == nil {
		return
	}
	if st, err := open(ctx); err == nil && st != nil {
		_ = SeedConfig(ctx, st)
	}
	var last string
	for {
		if ctx.Err() != nil {
			return
		}
		line := reconcile(ctx, open)
		if line != "" && line != last && logf != nil {
			logf("focus: %s", line)
		}
		last = line
		timer := time.NewTimer(15 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func reconcile(ctx context.Context, open func(context.Context) (*settings.Store, error)) string {
	st, err := open(ctx)
	if err != nil || st == nil {
		return ""
	}
	p, err := Load(ctx, st)
	if err != nil {
		return err.Error()
	}
	if !p.Active {
		if err := ClearExpired(ctx, st, time.Now()); err != nil {
			return err.Error()
		}
	}
	msg, err := SyncHostStore(ctx, st, p)
	if err != nil {
		return err.Error()
	}
	return msg
}
