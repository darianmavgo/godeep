package initd

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/apps/sh"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The board's autorun runs before the console shell (and the desktop),
// each line shown like a typed command, in order, even if one fails; the
// keyboard isn't involved, so nothing that takes it can swallow them.
func TestAutorunRunsFirst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &syncBuf{}
	term := tty.New(make(chan byte), out, false)
	defer term.Close()
	tab := proc.NewTable()
	env := sh.Env{Table: tab, TTY: term, Boot: time.Now()}
	init := tab.Spawn(ctx, 0, proc.Spec{Name: "init", Main: Main(env, "test", []string{"echo one", "nosuchcommand", "echo two"}, "")})
	defer init.Kill()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "type 'help'") {
		if time.Now().After(deadline) {
			t.Fatalf("no console shell:\n%s", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	s := out.String()
	i1, ie, i2, ish := strings.Index(s, "godeep$ echo one\none\n"), strings.Index(s, "nosuchcommand"), strings.Index(s, "godeep$ echo two\ntwo\n"), strings.Index(s, "type 'help'")
	if i1 < 0 || ie < i1 || i2 < ie || ish < i2 {
		t.Fatalf("autorun out of order or missing:\n%s", s)
	}
}

func TestStepLabel(t *testing.T) {
	for line, want := range map[string]string{
		"lsdev idle watchdog": "Counting devices", "wifi auto": "Joining Wi-Fi", "sleep 5": "Letting the gopher stretch",
		"bt": "Calling Bluetooth friends", "  ": "Getting ready", "checkup": "Running checkup",
	} {
		if got := stepLabel(line); got != want {
			t.Errorf("stepLabel(%q) = %q, want %q", line, got, want)
		}
	}
}
