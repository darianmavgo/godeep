package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"godeep/net/tailscale"
)

const defaultConfirmTailnet = "darianmavgo.github"

// testTailscale confirms that godeep can join and report Running on the
// expected tailnet (defaults to darianmavgo.github, or tailscale_config.tailnet).
func testTailscale(ctx context.Context, env Env) error {
	if env.Tailscale == nil {
		return errors.New("tailscale service is not initialized")
	}
	saved, _ := loadTailscaleConfig(ctx, env)
	want := firstNonEmpty(saved.Tailnet, defaultConfirmTailnet)
	if !env.Tailscale.Running() {
		var buf strings.Builder
		sub := env
		sub.Out = &buf
		if err := tailscaleAutoCmd(ctx, sub); err != nil {
			return fmt.Errorf("tailscale up (%s): %w (%s)", want, err, strings.TrimSpace(buf.String()))
		}
		if !env.Tailscale.Running() {
			return fmt.Errorf("tailscale not connected to %s: %s", want, strings.TrimSpace(buf.String()))
		}
	}
	st, err := env.Tailscale.Status(ctx)
	if err != nil {
		return err
	}
	note, err := tailscale.ConfirmTailnet(st, want)
	if err != nil {
		return err
	}
	return passed{note}
}
