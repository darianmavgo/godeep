package initd

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	_ "godeep/apps/coreutils" // sleep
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

// The board's autorun: a chain's lines run in order, each shown like a
// typed command, even if one fails; chains run at the same time, and the
// console shell doesn't wait for them (a chain stuck in "sleep 60" holds
// up nothing). The keyboard isn't involved, so nothing that takes it can
// swallow them.
func TestAutorunChains(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &syncBuf{}
	term := tty.New(make(chan byte), out, false)
	defer term.Close()
	tab := proc.NewTable()
	env := sh.Env{Table: tab, TTY: term, Boot: time.Now()}
	chains := [][]string{{"sleep 60", "echo late"}, {"echo one", "nosuchcommand", "echo two"}}
	init := tab.Spawn(ctx, 0, proc.Spec{Name: "init", Main: Main(env, "test", chains, "")})
	defer init.Kill()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "type 'help'") || !strings.Contains(out.String(), "\ntwo\n") {
		if time.Now().After(deadline) {
			t.Fatalf("a slow chain held up the others or the console shell:\n%s", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	s := out.String()
	// The chains' lines interleave; within one chain they keep their order.
	i1, ie, i2 := strings.Index(s, "godeep$ echo one"), strings.Index(s, "nosuchcommand: command not found"), strings.Index(s, "godeep$ echo two")
	if i1 < 0 || ie < i1 || i2 < ie {
		t.Fatalf("chain out of order or missing:\n%s", s)
	}
	if strings.Contains(s, "late") {
		t.Fatalf("a chain's second line ran before its first finished:\n%s", s)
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
