package sh

import (
	"context"
	"strings"
	"testing"
)

func TestJSJITSwitch(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	for _, x := range [][2]string{{"off", "is off (set"}, {"on", "is on (set"}, {"status", "is on (set"}, {"default", "(the default)"}} {
		out.Reset()
		if err := jsjitCmd(ctx, env, nil, []string{x[0]}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), x[1]) {
			t.Errorf("jsjit %s: %q", x[0], out.String())
		}
	}
	if err := jsjitCmd(ctx, env, nil, []string{"sideways"}); err == nil {
		t.Error("jsjit sideways is no error")
	}
}
