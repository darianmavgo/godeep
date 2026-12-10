package initd

import (
	"context"
	"strings"
	"testing"
	"time"

	"godeep/apps/sh"
	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

// startd runs the startup_services table once the boot's chains are done:
// a service after another starts only when that one has finished, and a
// disabled one not at all.
func TestStartServices(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &syncBuf{}
	term := tty.New(make(chan byte), out, false)
	defer term.Close()
	fs := vfs.New(ctx, nil)
	vol := memfs.New("GODEEPDATA")
	fs.Mount("GODEEPDATA", vol)
	st := settings.Open(vol)
	for _, v := range []settings.StartupService{
		{Name: "wifi", Run: "sleep 1; echo first", Enabled: true}, // replaces the seeded rows
		{Name: "tailscale", Run: "echo second", After: "wifi", Enabled: true},
		{Name: "off", Run: "echo never", Enabled: false},
	} {
		if err := st.PutStartupService(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	tab := proc.NewTable()
	env := sh.Env{Table: tab, TTY: term, Boot: time.Now(), FS: fs}
	init := tab.Spawn(ctx, 0, proc.Spec{Name: "init", Main: Main(env, "test", [][]string{{"echo boot"}}, "")})
	defer init.Kill()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "\nsecond\n") {
		if time.Now().After(deadline) {
			t.Fatalf("startup services didn't run:\n%s", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	s := out.String()
	// LastIndex: the output, not the echoed command line before it.
	if b, f, sc := strings.LastIndex(s, "boot\n"), strings.LastIndex(s, "first\n"), strings.LastIndex(s, "second\n"); b < 0 || f < b || sc < f {
		t.Fatalf("out of order (boot, then wifi, then tailscale):\n%s", s)
	}
	if strings.Contains(s, "\nnever\n") {
		t.Fatalf("a disabled service ran:\n%s", s)
	}
}
