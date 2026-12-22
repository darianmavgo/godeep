package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/proc"
	"godeep/net/tailscale"
	"godeep/pkg/gooutside"
)

const targetUsage = `usage: target [-a HOST:PORT] COMMAND
drive another godeep over GoOutside (default: the Mac on a USB-C cable, ` + gooutside.USBAddr + `;
TARGET=HOST:PORT, or TAILSCALE_PEER=NAME when TARGET is unset, or -a;
GOOUTSIDE_KEY=FILE is the ed25519 private key when the other side requires one):
  target sh CMD...                 run a shell command there
  target logs                      its kernel log
  target shot PATH                  save its screen (JPEG)
  target put PATH PATH              copy a file there (local, then remote)
  target push [PATH] [-reboot]      a kernel into its latest boot slot
                                   (default host:/bin/godeep-arm64/godeep-applem1.img)
  target reboot                    reboot it`

// targetCmd makes this godeep a client of another one: the dev station
// (godeep-hosted on the computer that builds) driving the Mac
// (docs/mac/DevStation.md).
func targetCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	addr := targetPeer(env)
	if len(args) >= 2 && args[0] == "-a" {
		addr, args = args[1], args[2:]
	}
	if len(args) == 0 {
		return errors.New(targetUsage)
	}
	addr = withTargetPort(addr)
	sub, args := args[0], args[1:]
	switch sub {
	case "sh", "logs", "shot", "put", "push", "reboot":
	default:
		return errors.New(targetUsage)
	}
	if env.Net == nil {
		return errors.New("no network")
	}
	cl, cleanup, resolved, err := dialGoOutsidePeer(ctx, env, addr)
	if err != nil {
		return err
	}
	defer cleanup()
	addr = resolved
	out := env.out()

	switch sub {
	case "sh":
		if len(args) == 0 {
			return errors.New("usage: target sh CMD...")
		}
		b, err := cl.Exec(ctx, strings.Join(args, " "))
		out.Write(b)
		return err
	case "logs":
		b, err := cl.Logs(ctx)
		out.Write(b)
		return err
	case "shot":
		if len(args) != 1 {
			return errors.New("usage: target shot PATH")
		}
		frame, err := cl.Frame(ctx)
		if err != nil {
			return err
		}
		if len(frame) == 0 {
			return errors.New("no screen (the other side has no display)")
		}
		if err := writeShellFile(ctx, env, args[0], frame); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %d bytes\n", args[0], len(frame))
	case "put":
		if len(args) != 2 {
			return errors.New("usage: target put FROM TO")
		}
		data, err := readShellFile(ctx, env, args[0])
		if err != nil {
			return err
		}
		if err := cl.Put(ctx, args[1], bytes.NewReader(data), int64(len(data))); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s -> %s %s (%d bytes)\n", args[0], addr, args[1], len(data))
	case "push":
		file, reboot := "host:/bin/godeep-arm64/godeep-applem1.img", false
		for _, a := range args {
			if a == "-reboot" {
				reboot = true
			} else {
				file = a
			}
		}
		data, err := readShellFile(ctx, env, file)
		if err != nil {
			return err
		}
		built := time.Now()
		if f, p, err := openPath(ctx, env, file); err == nil {
			if st, err := fs.Stat(f, p); err == nil {
				built = st.ModTime()
			}
		}
		res, err := cl.Push(ctx, data, built, "godeep (target push)")
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		fmt.Fprintf(out, "%s -> %s %s: %d KB in %.1fs (%.1f MB/s)\n", file, addr, gooutside.SlotImage,
			res.Gzipped/1024, res.Took.Seconds(), float64(res.Gzipped)/res.Took.Seconds()/1e6)
		if reboot {
			fmt.Fprintln(out, "rebooting it into the latest slot")
			cl.Reboot(ctx)
		}
	case "reboot":
		cl.Reboot(ctx)
	}
	return nil
}

// targetPeer is where GoOutside dials. TARGET wins. TAILSCALE_PEER is the
// tailnet name when TARGET is unset. Otherwise the USB gadget address.
func targetPeer(env Env) string {
	target, peer := os.Getenv("TARGET"), os.Getenv("TAILSCALE_PEER")
	for _, kv := range env.EnvVars {
		if v, ok := strings.CutPrefix(kv, "TARGET="); ok && v != "" {
			target = v
		}
		if v, ok := strings.CutPrefix(kv, "TAILSCALE_PEER="); ok && v != "" {
			peer = v
		}
	}
	switch {
	case target != "":
		return target
	case peer != "":
		return peer
	default:
		return gooutside.USBAddr
	}
}

// gooutsideClientConfig loads GOOUTSIDE_KEY when it is set: an OpenSSH
// ed25519 private key file the process can read. The shell's own
// GOOUTSIDE_KEY= assignment wins over the process environment.
func gooutsideClientConfig(env Env) (gooutside.ClientConfig, error) {
	var cfg gooutside.ClientConfig
	path := os.Getenv("GOOUTSIDE_KEY")
	for _, kv := range env.EnvVars {
		if v, ok := strings.CutPrefix(kv, "GOOUTSIDE_KEY="); ok && v != "" {
			path = v
		}
	}
	if path == "" {
		return cfg, nil
	}
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("GOOUTSIDE_KEY: %w", err)
	}
	priv, err := gooutside.ParseSSHPrivateKey(pemBytes)
	if err != nil {
		return cfg, fmt.Errorf("GOOUTSIDE_KEY: %w", err)
	}
	cfg.ClientKey = priv
	return cfg, nil
}

// withTargetPort adds GoOutside's port when addr is a host or tailnet name.
func withTargetPort(addr string) string {
	if strings.Contains(addr, ":") {
		return addr
	}
	return fmt.Sprintf("%s:%d", addr, gooutside.DefaultPort)
}

// dialGoOutsidePeer dials a GoOutside peer over LAN, USB-C, or Tailscale and
// returns the connected Client plus a cleanup func closing client and socket.
func dialGoOutsidePeer(ctx context.Context, env Env, addr string) (*gooutside.Client, func(), string, error) {
	if env.Net == nil {
		return nil, nil, "", errors.New("no network")
	}
	addr = withTargetPort(strings.TrimSpace(addr))
	var pc net.PacketConn
	var err error
	host, port, _ := net.SplitHostPort(addr)
	ip, parseErr := netip.ParseAddr(strings.TrimSuffix(host, "."))
	useTS := parseErr == nil && tailscale.IsTailnetIP(ip)
	if env.Tailscale != nil && env.Tailscale.Running() {
		if parseErr != nil {
			if tsp, ok := env.Tailscale.LookupPeer(host); ok {
				addr = net.JoinHostPort(tsp.String(), port)
				useTS = true
			} else if _, serr := env.Tailscale.Status(ctx); serr == nil {
				if tsp, ok := env.Tailscale.LookupPeer(host); ok {
					addr = net.JoinHostPort(tsp.String(), port)
					useTS = true
				}
			}
		}
	}
	if useTS && env.Tailscale != nil && env.Tailscale.Running() {
		pc, err = env.Tailscale.ListenPacket(ctx, "udp", ":0")
	} else {
		n, rerr := cap.Ready(ctx, env.Net)
		if rerr != nil {
			return nil, nil, "", rerr
		}
		pc, err = cap.ListenPacket(ctx, n, "udp", ":0")
	}
	if err != nil {
		return nil, nil, "", err
	}
	cfg, err := gooutsideClientConfig(env)
	if err != nil {
		pc.Close()
		return nil, nil, "", err
	}
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	cl, err := gooutside.DialWithConfig(dctx, pc, addr, cfg)
	cancel()
	if err != nil {
		pc.Close()
		return nil, nil, "", fmt.Errorf("%s: %w (is godeep-hosted running on the peer?)", addr, err)
	}
	cleanup := func() {
		_ = cl.Close()
		_ = pc.Close()
	}
	return cl, cleanup, addr, nil
}

func readShellFile(ctx context.Context, env Env, arg string) ([]byte, error) {
	f, p, err := openPath(ctx, env, arg)
	if err != nil {
		return nil, err
	}
	file, err := f.Open(p)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(ctxReader{ctx, file}, gooutside.MaxPut+1))
}

func writeShellFile(ctx context.Context, env Env, arg string, data []byte) error {
	w, p, err := writable(ctx, env, arg)
	if err != nil {
		return err
	}
	return w.WriteFile(p, data)
}
