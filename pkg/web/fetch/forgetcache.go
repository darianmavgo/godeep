package fetch

import (
	"context"
	"time"
)

// ForgetCache deletes the answers used since t, or with the zero time all: of
// those in memory all in either case.
func (f *Fetcher) ForgetCache(ctx context.Context, t time.Time) error {
	f.PurgeCache()
	f.forgetAlternatives() // all, with the cache, as BrowsingDataRemoverImpl
	if k, ok := f.Keeper.(interface {
		Forget(ctx context.Context, since time.Time) error
	}); ok {
		return k.Forget(ctx, t)
	}
	return nil
}
