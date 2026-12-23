package sh

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestAIShellLimit(t *testing.T) {
	for secs, want := range map[int]time.Duration{
		0: aiShellTimeout, -5: aiShellTimeout, 1: time.Second, 90: 90 * time.Second,
		1800: aiShellMaxTimeout, 1801: aiShellMaxTimeout, math.MaxInt: aiShellMaxTimeout,
	} {
		if got := aiShellLimit(secs); got != want {
			t.Errorf("aiShellLimit(%d) = %s, want %s", secs, got, want)
		}
	}
}

func TestAIRunShellTimeout(t *testing.T) {
	run := func(ctx context.Context, args string) (string, error) {
		return aiToolRunShell(ctx, Env{Sh: NewState()}, nil, json.RawMessage(args))
	}
	const note = "(stopped: the command hit its time limit of 1s; pass a larger timeout_seconds, at most 1800)"
	const forever = "while true; do true; done"

	t.Run("silent command", func(t *testing.T) {
		t.Parallel()
		start := time.Now()
		out, err := run(t.Context(), `{"command":"`+forever+`","timeout_seconds":1}`)
		if err != nil || !strings.HasSuffix(out, note) {
			t.Fatalf("out = %q, err = %v", out, err)
		}
		if d := time.Since(start); d < time.Second || d > 20*time.Second {
			t.Fatalf("stopped after %s", d)
		}
	})
	t.Run("output is kept", func(t *testing.T) {
		t.Parallel()
		out, err := run(t.Context(), `{"command":"echo before; `+forever+`","timeout_seconds":1}`)
		if err != nil || !strings.HasPrefix(out, "before\n") || !strings.HasSuffix(out, note) {
			t.Fatalf("out = %q, err = %v", out, err)
		}
	})
	t.Run("in time", func(t *testing.T) {
		t.Parallel()
		out, err := run(t.Context(), `{"command":"echo hi"}`)
		if err != nil || out != "hi\n" {
			t.Fatalf("out = %q, err = %v", out, err)
		}
	})
	t.Run("agent cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		out, _ := run(ctx, `{"command":"`+forever+`","timeout_seconds":30}`)
		if strings.Contains(out, "time limit") {
			t.Fatalf("a cancelled agent is not a time limit: %q", out)
		}
	})
}
