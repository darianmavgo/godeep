package gomium

import (
	"context"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

// What is learnt about servers with HTTP/3 is there at the next start, also if
// the browser ends before it was due to be written.
func TestKeepAlternatives(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	start := func(_ string, fn func(context.Context)) { go fn(context.Background()) }
	a := fetch.Alternative{Origin: "site.test", Port: "443", Until: time.Now().Add(time.Hour).Round(0)}

	f := fetch.New()
	key := alternativesKey
	table := settings.ForPackage[[]fetch.Alternative](st, ConfigPackage)
	if err := table.Put(t.Context(), key, []fetch.Alternative{a}); err != nil {
		t.Fatal(err)
	}
	stop := keepAlternatives(f, st, start, time.Hour)
	for i := 0; len(f.Alternatives()) == 0 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if got := f.Alternatives(); len(got) != 1 || got[0].Origin != a.Origin || !got[0].Until.Equal(a.Until) {
		t.Fatalf("at the start: %+v", got)
	}
	if err := f.ForgetCache(t.Context(), time.Time{}); err != nil {
		t.Fatal(err)
	}
	<-stop()
	if got, _, err := table.Get(t.Context(), key); err != nil || len(got) != 0 {
		t.Errorf("after the cache was cleared: %+v, %v", got, err)
	}
}
