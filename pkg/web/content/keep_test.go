package content

import (
	"net/http"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/mode"
)

func TestKeeping(t *testing.T) {
	if k := KeepingOf(nil); k != (Keeping{6, 10 * time.Minute, 3 * time.Minute}) {
		t.Errorf("Chromium's: %+v", k)
	}
	if m, err := mode.Builtin().Mode("native", mode.Platform()); err != nil || KeepingOf(m).Pages != 0 {
		t.Error("native keeps pages")
	}
}

func TestNoStore(t *testing.T) {
	for v, want := range map[string]bool{"": false, "no-cache": false, "no-store": true, "private, No-Store , max-age=0": true, "x-no-store": false} {
		if got := noStore(http.Header{"Cache-Control": {"private", v}}); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}

// TestRowsOfKeeping: the back_forward rows of browser_settings say how pages are
// kept.
func TestRowsOfKeeping(t *testing.T) {
	m := mode.Chromium()
	if got, want := KeepingOf(m), (Keeping{Pages: 6, For: 10 * time.Minute, NoStoreFor: 3 * time.Minute}); got != want {
		t.Errorf("Chromium: %+v, want %+v", got, want)
	}
	m = m.With("back_forward.pages", "2").With("back_forward.seconds", "30").With("back_forward.no_store_seconds", "7")
	if got, want := KeepingOf(m), (Keeping{Pages: 2, For: 30 * time.Second, NoStoreFor: 7 * time.Second}); got != want {
		t.Errorf("changed rows: %+v, want %+v", got, want)
	}
}
