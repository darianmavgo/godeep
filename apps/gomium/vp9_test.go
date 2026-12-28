package gomium

import (
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

func TestVP9FollowsTheMachine(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	if !VP9(t.Context(), st, false) || !VP9(t.Context(), nil, false) {
		t.Error("off where software decodes")
	}
	if VP9(t.Context(), st, true) || VP9(t.Context(), nil, true) {
		t.Error("on where hardware decodes")
	}
	for _, on := range []bool{true, false} {
		if err := settings.ForPackage[bool](st, ConfigPackage).Put(t.Context(), "vp9", on); err != nil {
			t.Fatal(err)
		}
		if VP9(t.Context(), st, true) != on || VP9(t.Context(), st, false) != on {
			t.Errorf("the choice %v doesn't count", on)
		}
	}
	for platform, want := range map[string]string{"windows": "true", "linux": "true", "macos": "false"} {
		m, err := mode.Builtin().Mode("gomium162", platform)
		if err != nil || m.Get("media.vp9") != want {
			t.Errorf("%s: %q, %v", platform, m.Get("media.vp9"), err)
		}
	}
}
