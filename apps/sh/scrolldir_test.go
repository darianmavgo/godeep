package sh

import (
	"io"
	"testing"

	"godeep/pkg/settings"
)

// The default direction is standard, also over a row an older build stored
// with its own default ("natural": true), and a choice of natural sticks.
func TestScrollDirection(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	env.Out = io.Discard
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, p := inputPrefs(ctx, st); p.tuning().Natural {
		t.Error("a new database scrolls natural")
	}
	old := map[string]any{"speed": 150, "scroll": 80, "natural": true, "tap": true}
	if err := st.Put(ctx, settings.DesktopPrefs, "pointer", old); err != nil {
		t.Fatal(err)
	}
	if _, p := inputPrefs(ctx, st); p.Natural || p.Speed != 150 || p.Scroll != 80 {
		t.Errorf("an older build's row reads %+v", p)
	}
	for _, dir := range []string{"natural", "standard"} {
		if err := mouseCmd(ctx, env, nil, []string{"direction", dir}); err != nil {
			t.Fatal(err)
		}
		if _, p := inputPrefs(ctx, st); p.direction() != dir || p.Speed != 150 {
			t.Errorf("after direction %s: %+v", dir, p)
		}
	}
	if err := mouseCmd(ctx, env, nil, []string{"direction", "up"}); err == nil {
		t.Error("direction up is accepted")
	}
}
