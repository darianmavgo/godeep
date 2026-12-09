//go:build !godeep

package sh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"godeep/kernel/cap"
)

func runHostTailscaleStatus(ctx context.Context, env Env) error {
	return runHostTailscale(ctx, env, "status")
}

func runHostTailscaleIP(ctx context.Context, env Env) error {
	return runHostTailscale(ctx, env, "ip", "-4")
}

func runHostTailscale(ctx context.Context, env Env, args ...string) error {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return errors.New("tailscale: the tailscale CLI is not installed on this host (or run: tailscale up)")
	}
	cmd := exec.CommandContext(ctx, "tailscale", args...)
	cmd.Stdout = env.out()
	cmd.Stderr = env.out()
	return cmd.Run()
}

// tailscalePing resolves host to a Tailscale IPv4 address via the host CLI
// and sends one UDP datagram to port 5640.
func tailscalePing(ctx context.Context, env Env, host string) error {
	ip := host
	if net.ParseIP(host) == nil {
		if _, err := exec.LookPath("tailscale"); err != nil {
			return errors.New("tailscale: not running and host CLI is not installed")
		}
		out, err := exec.CommandContext(ctx, "tailscale", "ip", "-4", host).Output()
		if err != nil {
			return fmt.Errorf("tailscale ip %s: %w", host, err)
		}
		ip = strings.TrimSpace(string(out))
		ip, _, _ = strings.Cut(ip, "\n")
		if net.ParseIP(ip) == nil {
			return fmt.Errorf("tailscale ip %s: %q", host, ip)
		}
	}
	if env.Net == nil {
		return errors.New("no network")
	}
	n, err := cap.Ready(ctx, env.Net)
	if err != nil {
		return err
	}
	pc, err := cap.ListenPacket(ctx, n, "udp", ":0")
	if err != nil {
		return err
	}
	defer pc.Close()
	dst, err := net.ResolveUDPAddr("udp", net.JoinHostPort(ip, "5640"))
	if err != nil {
		return err
	}
	if _, err := pc.WriteTo([]byte("godeep"), dst); err != nil {
		return fmt.Errorf("udp %s:5640: %w", ip, err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	_, from, err := pc.ReadFrom(buf)
	out := env.out()
	if err != nil {
		fmt.Fprintf(out, "udp %s:5640 from %s: probe sent, no reply (%v)\n", ip, pc.LocalAddr(), err)
		return nil
	}
	fmt.Fprintf(out, "udp %s:5640 from %s: reply from %s\n", ip, pc.LocalAddr(), from)
	return nil
}
