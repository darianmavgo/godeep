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
	var lastTok settings.ChangeToken
	var hasTok, activeBlock bool
	for {
		if ctx.Err() != nil {
			return
		}
		if st, err := open(ctx); err == nil && st != nil {
			tok := st.ChangeToken()
			if activeBlock || !hasTok || tok != lastTok {
				hasTok = true
				lastTok = tok
				var line string
				line, activeBlock = reconcile(ctx, st)
				if line != "" && line != last && logf != nil {
					logf("focus: %s", line)
				}
				last = line
			}
		}
		timer := time.NewTimer(15 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func reconcile(ctx context.Context, st *settings.Store) (string, bool) {
	if st == nil {
		return "", false
	}
	p, err := Load(ctx, st)
	if err != nil {
		return err.Error(), false
	}
	now := time.Now()
	if !p.Active {
		if err := ClearExpired(ctx, st, now); err != nil {
			return err.Error(), false
		}
	}
	if !shouldApply(ctx, st, p, now) {
		return "", p.Active
	}
	msg, err := SyncHostStore(ctx, st, p)
	if err != nil {
		return err.Error(), p.Active
	}
	return msg, p.Active
}
