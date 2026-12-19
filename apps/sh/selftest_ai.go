package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/pkg/ai"
)

// testAgy verifies `agy` natively against the real Gemini API over the Mac's
// Wi-Fi and TLS stack: streaming reply + a real read-only tool-calling turn.
// Marked "asked" in selftest because it needs internet access and GEMINI_API_KEY.
func testAgy(ctx context.Context, env Env) error {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	var notes []string
	note := func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }
	fail := func(step string, err error) error {
		return fmt.Errorf("%s: %w (%s)", step, err, strings.Join(notes, "; "))
	}

	if guestTarget(env) == "mac" {
		if _, err := waitGodeepData(ctx, env, 15*time.Second); err != nil {
			return fail("godeep.db", err)
		}
		if err := ensureOnlineForTest(ctx, env, note); err != nil {
			return fail("network", err)
		}
		// Wait for NTP wall clock so TLS certificate verification succeeds.
		wctx, stop := context.WithTimeout(ctx, 25*time.Second)
		synced := pollUntil(wctx, func() bool { return wallNow(env)().Year() >= 2025 })
		stop()
		if !synced {
			return fail("clock", fmt.Errorf("wall clock still %s (NTP not synced)", wallNow(env)().Format(time.RFC3339)))
		}
		note("clock %s", wallNow(env)().UTC().Format("2006-01-02 15:04Z"))
	}

	cred, src, err := aiLoadCredential(ctx, env, ai.ProviderAntigravity)
	if err != nil {
		return fail("auth", err)
	}
	model := aiResolveModel(ctx, env, ai.ProviderAntigravity, "")
	note("auth=%s (%s), model=%s", cred.Kind, src, model)

	// 1. Plain streaming reply.
	var out1 bytes.Buffer
	env1 := env
	env1.Out = &out1
	env1.TTY = nil
	t0 := time.Now()
	sess1 := &ai.Session{
		ID:       "selftest-agy-1",
		Provider: ai.ProviderAntigravity,
		Model:    model,
		Cwd:      env.Cwd,
	}
	if err := aiTurn(ctx, env1, nil, sess1, &aiOpts{print: true, noTools: true, maxTurns: 1}, "Reply with the single word OK."); err != nil {
		return fail("stream", err)
	}
	reply1 := strings.TrimSpace(out1.String())
	if !strings.Contains(strings.ToUpper(reply1), "OK") {
		return fail("stream", fmt.Errorf("unexpected reply %q", reply1))
	}
	note("stream OK in %v", clipTime(t0))

	// 2. Real multi-turn tool call (read_file on /proc/version, read-only).
	var out2 bytes.Buffer
	env2 := env
	env2.Out = &out2
	env2.TTY = nil
	t1 := time.Now()
	sess2 := &ai.Session{
		ID:       "selftest-agy-2",
		Provider: ai.ProviderAntigravity,
		Model:    model,
		Cwd:      env.Cwd,
	}
	if err := aiTurn(ctx, env2, nil, sess2, &aiOpts{print: true, maxTurns: 4}, "Call read_file on /proc/version, then reply with the first word of that file."); err != nil {
		return fail("tool", err)
	}
	toolCalls := 0
	for _, m := range sess2.Messages {
		toolCalls += len(m.ToolCalls)
	}
	reply2 := strings.TrimSpace(out2.String())
	if toolCalls == 0 {
		return fail("tool", fmt.Errorf("expected read_file tool call, got reply %q", reply2))
	}
	note("tool (%d calls) in %v", toolCalls, clipTime(t1))

	return passed{strings.Join(notes, "; ")}
}

// ensureOnlineForTest checks whether DNS/internet already works and, on the
// Mac when not yet associated, joins the best saved Wi-Fi network.
func ensureOnlineForTest(ctx context.Context, env Env, note func(string, ...any)) error {
	if lookup(ctx, env) == nil {
		note("already online")
		return nil
	}
	var radio wifiRadio
	wctx, stop := context.WithTimeout(ctx, 40*time.Second)
	up := pollUntil(wctx, func() bool {
		r, _, _, err := findWifi(env)
		if err != nil || r == nil {
			return false
		}
		radio = r
		return r.Snapshot().Booted
	})
	stop()
	if !up {
		return errors.New("wifi radio not ready")
	}
	if !radio.Snapshot().Associated {
		seen, err := radio.Scan(ctx)
		if err != nil {
			return fmt.Errorf("wifi scan: %w", err)
		}
		saved, err := loadNetworks(ctx, env)
		if err != nil {
			return fmt.Errorf("saved networks: %w", err)
		}
		n, ok := brcmfmac.PickNetwork(saved, seen)
		if !ok {
			return fmt.Errorf("none of %d saved networks in range", len(saved))
		}
		if err := joinNetwork(ctx, env, n, false); err != nil {
			return fmt.Errorf("wifi join: %w", err)
		}
	}
	return online(ctx, env, note)
}
