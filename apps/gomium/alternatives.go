package gomium

import (
	"context"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

const (
	alternativesKey  = "http3_servers " // and the mode; of ConfigPackage, []fetch.Alternative
	alternativesWait = 60 * time.Second // kUpdatePrefsDelay
)

// KeepAlternatives has f know from the start which servers have HTTP/3, and
// writes to st what it learns. start runs a function on a goroutine of the
// process. stop has the rest written; the channel it returns is closed after that.
func KeepAlternatives(f *fetch.Fetcher, st *settings.Store, start func(name string, fn func(context.Context))) (stop func() <-chan struct{}) {
	return keepAlternatives(f, st, start, alternativesWait)
}

func keepAlternatives(f *fetch.Fetcher, st *settings.Store, start func(string, func(context.Context)), wait time.Duration) func() <-chan struct{} {
	table := settings.ForPackage[[]fetch.Alternative](st, ConfigPackage)
	key := alternativesKey
	if m := f.Mode(); m != nil {
		key += m.Name
	}
	news, done := make(chan struct{}, 1), make(chan struct{})
	ending, end := context.WithCancel(context.Background())
	start("gomium-http3-servers", func(ctx context.Context) {
		defer close(done)
		known, _, _ := table.Get(ctx, key) // unreadable: they are learnt again
		f.KeepAlternatives(known, func() {
			select {
			case news <- struct{}{}:
			default:
			}
		})
		for {
			select {
			case <-news:
				select {
				case <-time.After(wait):
				case <-ending.Done():
				case <-ctx.Done():
					return
				}
			case <-ending.Done():
				select {
				case <-news:
				default:
					return
				}
			case <-ctx.Done():
				return
			}
			_ = table.Put(ctx, key, f.Alternatives()) // a disk that can't be written: they are learnt again
		}
	})
	return func() <-chan struct{} {
		end()
		return done
	}
}
