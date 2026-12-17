package sh

import (
	"context"
	"strings"
	"testing"
)

func TestKeybindCmd(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)

	if err := keybindCmd(ctx, env, nil, []string{"ls"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"macos", "omarchy"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("keybind ls missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	if err := keybindCmd(ctx, env, nil, []string{"macos", "--target", "godeep"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `set to "macos"`) {
		t.Fatalf("apply output:\n%s", out.String())
	}

	out.Reset()
	if err := keybindCmd(ctx, env, nil, []string{"status"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "active profile: macos") {
		t.Fatalf("status output:\n%s", out.String())
	}

	out.Reset()
	if err := keybindCmd(ctx, env, nil, []string{"show", "macos"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "SUPER + W") || !strings.Contains(out.String(), "send CTRL + W") {
		t.Fatalf("show output:\n%s", out.String())
	}
}
