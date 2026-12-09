//go:build godeep

package sh

import (
	"context"
	"net/netip"

	"godeep/net/tailscale"
)

func runHostTailscaleStatus(_ context.Context, _ Env) error {
	return tailscale.ErrNotRunning
}

func runHostTailscaleIP(_ context.Context, _ Env) error {
	return tailscale.ErrNotRunning
}

func tailscalePing(_ context.Context, _ Env, target string) error {
	if ip, err := netip.ParseAddr(target); err == nil && tailscale.IsTailnetIP(ip) {
		return tailscale.ErrNotRunning
	}
	return tailscale.ErrNotRunning
}
