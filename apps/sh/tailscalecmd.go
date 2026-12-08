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
	"godeep/kernel/proc"
)

func init() {
	builtins["tailscale"] = builtin{
		"tailscale status | ip | ping HOST: the host's tailscaled (status, ip -4). ping sends one UDP packet to HOST:5640, the GoOutside port, from this shell's network",
		tailscaleCmd,
	}
}

func tailscaleCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: tailscale status | ip | ping HOST")
	}
	// Tailscale is optional: without the host's CLI only a ping to a literal
	// IP works, so say so plainly instead of an exec error.
	if _, err := exec.LookPath("tailscale"); err != nil && (args[0] != "ping" || len(args) != 2 || net.ParseIP(args[1]) == nil) {
		return errors.New("tailscale: the tailscale CLI is not installed on this host (optional; brew install tailscale)")
	}
	switch args[0] {
	case "status":
		return runTailscale(ctx, env, "status")
	case "ip":
		return runTailscale(ctx, env, "ip", "-4")
	case "ping":
		if len(args) != 2 {
			return errors.New("usage: tailscale ping HOST")
		}
		return tailscalePing(ctx, env, args[1])
	default:
		return fmt.Errorf("tailscale: unsupported %q (status, ip, ping)", args[0])
	}
}

func runTailscale(ctx context.Context, env Env, args ...string) error {
	cmd := exec.CommandContext(ctx, "tailscale", args...)
	cmd.Stdout = env.out()
	cmd.Stderr = env.out()
	return cmd.Run()
}

// tailscalePing resolves host to a Tailscale IPv6 address and writes one UDP
// datagram to port 5640. A timeout or refusal still means the packet left
// this process; the error text says which.
func tailscalePing(ctx context.Context, env Env, host string) error {
	ip := host
	if net.ParseIP(host) == nil {
		out, err := exec.CommandContext(ctx, "tailscale", "ip", "-6", host).Output()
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
