package content

import (
	"net/http"
	"testing"
	"time"

	"godeep/pkg/web/mode"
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
