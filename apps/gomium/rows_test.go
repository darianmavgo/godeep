package gomium

import (
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// TestRowOfCache: cache.megabytes of browser_settings is how long the file of
// kept answers gets.
func TestRowOfCache(t *testing.T) {
	f := fetch.New()
	f.SetMode(mode.Chromium().With("cache.megabytes", "7"))
	if got := cacheBytes(t.Context(), f, settings.Open(memfs.New("GODEEPDATA"))); got != 7<<20 {
		t.Errorf("%d bytes", got)
	}
}
