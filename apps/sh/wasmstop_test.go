package sh

import (
	"context"
	"strings"
	"testing"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/v8"
)

// Each of the two switches of the engine leaves the other alone.
func TestWasmStopSwitch(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	tab := settings.ForPackage[v8.Settings](st, v8.SettingsPackage)
	for _, x := range []struct {
		cmd  string
		says string
		want v8.Settings
	}{
		{"wasmstop status", "is on", v8.Settings{}},
		{"wasmstop off", "is off", v8.Settings{NativeLoops: true, WasmUnchecked: true}},
		{"jsjit off", "is off", v8.Settings{WasmUnchecked: true}},
		{"wasmstop on", "is on", v8.Settings{}},
		{"jsjit default", "(the default)", v8.Settings{}},
	} {
		out.Reset()
		name, arg, _ := strings.Cut(x.cmd, " ")
		if err := builtins[name].run(ctx, env, nil, []string{arg}); err != nil {
			t.Fatal(err)
		}
		if s, _, _ := tab.Get(ctx, v8.SettingsKey); s != x.want || !strings.Contains(out.String(), x.says) {
			t.Errorf("%s: %+v, %q", x.cmd, s, out.String())
		}
	}
}

func TestWasmStopTest(t *testing.T) {
	env, _, out := settingsEnv(t)
	p := proc.NewTable().Spawn(t.Context(), 0, proc.Spec{Name: "wasmstop", Main: func(ctx context.Context, p *proc.Proc) error {
		return wasmstopCmd(ctx, env, p, []string{"test"})
	}})
	if err := p.Wait(t.Context()); err != nil {
		t.Error(err)
	}
	t.Log(out.String())
}
