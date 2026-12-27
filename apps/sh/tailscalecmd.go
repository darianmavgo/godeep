package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"runtime"
	"sort"
	"strings"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/proc"
	"godeep/net/tailscale"
	"godeep/pkg/settings"
)

func init() {
	builtins["tailscale"] = builtin{
		"tailscale [status | up | down | logout | peers | ui | save | auto [on|off] | ip | ping HOST]: connect and manage your tailnet",
		tailscaleCmd,
	}
}

func tailscaleCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return tailscaleSummaryCmd(ctx, env)
	}
	switch args[0] {
	case "up":
		return tailscaleUpCmd(ctx, env, args[1:])
	case "save":
		return tailscaleSaveCmd(ctx, env, args[1:])
	case "auto":
		if len(args) == 1 {
			return tailscaleAutoCmd(ctx, env)
		}
		if len(args) == 2 {
			var val string
			switch strings.ToLower(args[1]) {
			case "on", "true", "1", "yes":
				val = "true"
			case "off", "false", "0", "no":
				val = "false"
			default:
				return fmt.Errorf("tailscale auto: expected on or off, got %q", args[1])
			}
			if err := saveTailscaleConfig(ctx, env, tailscaleSavedConfig{Auto: val}, true); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "tailscale: auto-connect set to %s\n", val)
			return nil
		}
		return errors.New("usage: tailscale auto [on|off]")
	case "down":
		if len(args) != 1 {
			return errors.New("usage: tailscale down")
		}
		if env.Tailscale == nil || (!env.Tailscale.Running() && !env.Tailscale.Snapshot().Starting) {
			fmt.Fprintln(env.out(), "tailscale: not running")
			return nil
		}
		return env.Tailscale.Down()
	case "logout":
		if len(args) != 1 {
			return errors.New("usage: tailscale logout")
		}
		if env.Tailscale == nil {
			return errors.New("tailscale: service is not initialized (no network)")
		}
		if err := env.Tailscale.Logout(); err != nil {
			return err
		}
		fmt.Fprintln(env.out(), "tailscale: disconnected and cleared saved node state")
		return nil
	case "peers":
		if env.Tailscale != nil && env.Tailscale.Running() {
			st, err := env.Tailscale.Status(ctx)
			if err != nil {
				return err
			}
			peers := sortTailscalePeers(st.Peers)
			if len(peers) == 0 {
				fmt.Fprintln(env.out(), "no tailnet peers")
				return nil
			}
			w := table(env.out())
			fmt.Fprintln(w, "NAME\tIP\tDNS\tOS\tSTATE")
			for _, p := range peers {
				ip := "-"
				if len(p.IPs) > 0 {
					ip = p.IPs[0].String()
				}
				state := "offline"
				if p.Online {
					state = "online"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
					firstNonEmpty(p.HostName, "-"),
					ip,
					firstNonEmpty(strings.TrimSuffix(p.DNSName, "."), "-"),
					firstNonEmpty(p.OS, "-"),
					state)
			}
			return w.Flush()
		}
		return runHostTailscaleStatus(ctx, env)
	case "ui":
		if env.OpenGio != nil {
			return env.OpenGio(ctx, settingsTitle, newSettingsApp(env, "tailscale", ""))
		}
		return tailscaleSummaryCmd(ctx, env)
	case "status":
		if env.Tailscale != nil && env.Tailscale.Running() {
			st, err := env.Tailscale.Status(ctx)
			if err != nil {
				return err
			}
			fmt.Fprint(env.out(), tailscale.FormatStatus(st))
			return nil
		}
		return runHostTailscaleStatus(ctx, env)
	case "ip":
		if env.Tailscale != nil && env.Tailscale.Running() {
			v4, v6, ok := env.Tailscale.IPs()
			if !ok {
				return tailscale.ErrNotRunning
			}
			if v4.IsValid() {
				fmt.Fprintln(env.out(), v4)
			}
			if v6.IsValid() {
				fmt.Fprintln(env.out(), v6)
			}
			return nil
		}
		return runHostTailscaleIP(ctx, env)
	case "ping":
		if len(args) != 2 {
			return errors.New("usage: tailscale ping HOST")
		}
		if env.Tailscale != nil && env.Tailscale.Running() {
			res, err := env.Tailscale.Ping(ctx, args[1])
			if err != nil {
				return err
			}
			mode := "direct"
			if !res.Direct {
				mode = "derp:" + res.DERP
			}
			fmt.Fprintf(env.out(), "pong from %s (%s) in %s (%s)\n", res.NodeName, res.IP, res.Latency.Round(time.Millisecond), mode)
			return nil
		}
		return tailscalePing(ctx, env, args[1])
	default:
		return fmt.Errorf("tailscale: unsupported %q (status, up, down, logout, peers, ui, save, auto, ip, ping)", args[0])
	}
}

func tailscaleSummaryCmd(ctx context.Context, env Env) error {
	out := env.out()
	if env.Tailscale == nil {
		fmt.Fprintln(out, "tailscale: unavailable (no network)")
		fmt.Fprintln(out, "usage: tailscale status | up | down | logout | peers | ui | save | auto [on|off] | ip | ping HOST")
		return nil
	}
	snap := env.Tailscale.Snapshot()
	saved, _ := loadTailscaleConfig(ctx, env)
	switch {
	case snap.Running:
		ip := "-"
		if len(snap.Status.Self.IPs) > 0 {
			ip = snap.Status.Self.IPs[0].String()
		}
		fmt.Fprintf(out, "tailscale: running (%s) tailnet=%s peers=%d\n", ip, orDash(snap.Status.TailnetName), len(snap.Status.Peers))
	case snap.AuthURL != "":
		fmt.Fprintf(out, "tailscale: waiting for sign-in: %s\n", snap.AuthURL)
	case snap.Starting:
		fmt.Fprintf(out, "tailscale: connecting as %s…\n", firstNonEmpty(snap.Hostname, defaultTailscaleHostname()))
	default:
		fmt.Fprintf(out, "tailscale: stopped (hostname=%s, auto=%s, saved_state=%v)\n",
			firstNonEmpty(saved.Hostname, defaultTailscaleHostname()),
			firstNonEmpty(saved.Auto, "default"),
			env.Tailscale.HasSavedState())
		if snap.LastError != "" {
			fmt.Fprintf(out, "last error: %s\n", snap.LastError)
		}
	}
	fmt.Fprintln(out, "usage: tailscale status | up | down | logout | peers | ui | save | auto [on|off] | ip | ping HOST")
	return nil
}

// sortTailscalePeers returns a copy sorted online-first, then case-insensitive hostname.
func sortTailscalePeers(peers []tailscale.Peer) []tailscale.Peer {
	cp := make([]tailscale.Peer, len(peers))
	copy(cp, peers)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].Online != cp[j].Online {
			return cp[i].Online
		}
		ni := strings.ToLower(firstNonEmpty(cp[i].HostName, cp[i].DNSName))
		nj := strings.ToLower(firstNonEmpty(cp[j].HostName, cp[j].DNSName))
		return ni < nj
	})
	return cp
}

type tailscaleSavedConfig struct {
	Hostname   string
	AuthKey    string
	ControlURL string
	Tailnet    string
	Auto       string
}

func loadTailscaleConfig(ctx context.Context, env Env) (tailscaleSavedConfig, error) {
	var cfg tailscaleSavedConfig
	vol, err := godeepData(ctx, env)
	if err != nil {
		return cfg, err
	}
	st := settings.Open(vol)
	_, _ = st.Get(ctx, settings.TailscaleConfig, "hostname", &cfg.Hostname)
	_, _ = st.Get(ctx, settings.TailscaleConfig, "auth_key", &cfg.AuthKey)
	_, _ = st.Get(ctx, settings.TailscaleConfig, "control_url", &cfg.ControlURL)
	_, _ = st.Get(ctx, settings.TailscaleConfig, "tailnet", &cfg.Tailnet)
	_, _ = st.Get(ctx, settings.TailscaleConfig, "auto", &cfg.Auto)
	if cfg.AuthKey == "" {
		if v, ok, err := st.Secret(ctx, "TS_AUTHKEY"); err == nil && ok && strings.TrimSpace(v) != "" {
			cfg.AuthKey = strings.TrimSpace(v)
		}
	}
	return cfg, nil
}

func parseTailscaleFlags(args []string) (tailscaleSavedConfig, bool, bool, error) {
	var cfg tailscaleSavedConfig
	var autoSet, ephemeral bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		nextVal := func(name string) (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s requires a value", name)
			}
			i++
			return args[i], nil
		}
		switch {
		case arg == "--hostname" || arg == "-hostname":
			v, err := nextVal(arg)
			if err != nil {
				return cfg, autoSet, ephemeral, err
			}
			cfg.Hostname = v
		case strings.HasPrefix(arg, "--hostname="):
			cfg.Hostname = strings.TrimPrefix(arg, "--hostname=")
		case arg == "--authkey" || arg == "-authkey":
			v, err := nextVal(arg)
			if err != nil {
				return cfg, autoSet, ephemeral, err
			}
			cfg.AuthKey = v
		case strings.HasPrefix(arg, "--authkey="):
			cfg.AuthKey = strings.TrimPrefix(arg, "--authkey=")
		case arg == "--control" || arg == "-control":
			v, err := nextVal(arg)
			if err != nil {
				return cfg, autoSet, ephemeral, err
			}
			cfg.ControlURL = v
		case strings.HasPrefix(arg, "--control="):
			cfg.ControlURL = strings.TrimPrefix(arg, "--control=")
		case arg == "--tailnet" || arg == "-tailnet":
			v, err := nextVal(arg)
			if err != nil {
				return cfg, autoSet, ephemeral, err
			}
			cfg.Tailnet = v
		case strings.HasPrefix(arg, "--tailnet="):
			cfg.Tailnet = strings.TrimPrefix(arg, "--tailnet=")
		case arg == "--ephemeral":
			ephemeral = true
		case arg == "--auto":
			cfg.Auto = "true"
			autoSet = true
		case strings.HasPrefix(arg, "--auto="):
			cfg.Auto = strings.TrimPrefix(arg, "--auto=")
			autoSet = true
		default:
			return cfg, autoSet, ephemeral, fmt.Errorf("tailscale: unknown flag %q", arg)
		}
	}
	return cfg, autoSet, ephemeral, nil
}

func tailscaleUpCmd(ctx context.Context, env Env, args []string) error {
	if env.Tailscale == nil {
		return errors.New("tailscale: service is not initialized (no network)")
	}
	if env.Tailscale.Running() {
		v4, _, _ := env.Tailscale.IPs()
		fmt.Fprintf(env.out(), "tailscale: already running (%s)\n", v4)
		return nil
	}
	flags, _, ephemeral, err := parseTailscaleFlags(args)
	if err != nil {
		return err
	}
	saved, _ := loadTailscaleConfig(ctx, env)
	hostname := firstNonEmpty(flags.Hostname, saved.Hostname, defaultTailscaleHostname())
	authKey := firstNonEmpty(flags.AuthKey, saved.AuthKey)
	controlURL := firstNonEmpty(flags.ControlURL, saved.ControlURL)

	if env.Net != nil {
		rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
		_, rerr := cap.Ready(rctx, env.Net)
		rcancel()
		if rerr != nil {
			return fmt.Errorf("tailscale: network not ready: %w", rerr)
		}
	}

	out := env.out()
	fmt.Fprintf(out, "tailscale: connecting as %q...\n", hostname)
	uctx, ucancel := context.WithTimeout(ctx, 60*time.Second)
	defer ucancel()
	err = env.Tailscale.Up(uctx, tailscale.Config{
		Hostname:   hostname,
		AuthKey:    authKey,
		ControlURL: controlURL,
		Ephemeral:  ephemeral,
		Logf: func(format string, a ...any) {
			msg := fmt.Sprintf(format, a...)
			if strings.Contains(msg, "login.tailscale.com") || strings.Contains(msg, "http") || strings.Contains(msg, "AuthURL") {
				fmt.Fprintf(out, "tailscale: %s\n", msg)
			}
		},
	})
	if err != nil {
		return err
	}
	v4, v6, _ := env.Tailscale.IPs()
	var ips []netip.Addr
	if v4.IsValid() {
		ips = append(ips, v4)
	}
	if v6.IsValid() {
		ips = append(ips, v6)
	}
	fmt.Fprintf(out, "tailscale: connected as %s (%v)\n", hostname, ips)
	return nil
}

func saveTailscaleConfig(ctx context.Context, env Env, cfg tailscaleSavedConfig, autoSet bool) error {
	vol, err := godeepData(ctx, env)
	if err != nil {
		return err
	}
	st := settings.Open(vol)
	if cfg.Hostname != "" {
		if err := st.Put(ctx, settings.TailscaleConfig, "hostname", cfg.Hostname); err != nil {
			return err
		}
	}
	if cfg.AuthKey != "" {
		if err := st.Put(ctx, settings.TailscaleConfig, "auth_key", cfg.AuthKey); err != nil {
			return err
		}
	}
	if cfg.ControlURL != "" {
		if err := st.Put(ctx, settings.TailscaleConfig, "control_url", cfg.ControlURL); err != nil {
			return err
		}
	}
	if cfg.Tailnet != "" {
		if err := st.Put(ctx, settings.TailscaleConfig, "tailnet", cfg.Tailnet); err != nil {
			return err
		}
	}
	if autoSet {
		if err := st.Put(ctx, settings.TailscaleConfig, "auto", cfg.Auto); err != nil {
			return err
		}
	} else {
		var cur string
		if ok, err := st.Get(ctx, settings.TailscaleConfig, "auto", &cur); err != nil || !ok || cur == "" {
			if err := st.Put(ctx, settings.TailscaleConfig, "auto", "true"); err != nil {
				return err
			}
		}
	}
	return nil
}

// putTailscaleConfig writes all editable Tailscale fields, deleting keys left empty.
func putTailscaleConfig(ctx context.Context, env Env, cfg tailscaleSavedConfig) error {
	vol, err := godeepData(ctx, env)
	if err != nil {
		return err
	}
	st := settings.Open(vol)
	write := func(k, v string) error {
		v = strings.TrimSpace(v)
		if v == "" {
			return st.Delete(ctx, settings.TailscaleConfig, k)
		}
		return st.Put(ctx, settings.TailscaleConfig, k, v)
	}
	for _, kv := range [][2]string{
		{"hostname", cfg.Hostname},
		{"auth_key", cfg.AuthKey},
		{"control_url", cfg.ControlURL},
		{"tailnet", cfg.Tailnet},
		{"auto", cfg.Auto},
	} {
		if err := write(kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

// tailscaleConnect brings up env.Tailscale using saved configuration.
func tailscaleConnect(ctx context.Context, env Env, out io.Writer) error {
	if env.Tailscale == nil {
		return errors.New("tailscale: service is not initialized (no network)")
	}
	if env.Tailscale.Running() {
		return nil
	}
	if out == nil {
		out = io.Discard
	}
	saved, _ := loadTailscaleConfig(ctx, env)
	hostname := firstNonEmpty(saved.Hostname, defaultTailscaleHostname())
	if env.Net != nil {
		rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
		_, rerr := cap.Ready(rctx, env.Net)
		rcancel()
		if rerr != nil {
			return fmt.Errorf("tailscale: network not ready: %w", rerr)
		}
	}
	timeout := 60 * time.Second
	if saved.AuthKey == "" && !env.Tailscale.HasSavedState() {
		timeout = 3 * time.Minute
	}
	uctx, ucancel := context.WithTimeout(ctx, timeout)
	defer ucancel()
	return env.Tailscale.Up(uctx, tailscale.Config{
		Hostname:   hostname,
		AuthKey:    saved.AuthKey,
		ControlURL: saved.ControlURL,
		Logf: func(format string, a ...any) {
			msg := fmt.Sprintf(format, a...)
			if strings.Contains(msg, "login.tailscale.com") || strings.Contains(msg, "http") || strings.Contains(msg, "AuthURL") {
				fmt.Fprintf(out, "tailscale: %s\n", msg)
			}
		},
	})
}

func tailscaleSaveCmd(ctx context.Context, env Env, args []string) error {
	flags, autoSet, _, err := parseTailscaleFlags(args)
	if err != nil {
		return err
	}
	if err := saveTailscaleConfig(ctx, env, flags, autoSet); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "saved Tailscale config in %s (tailscale_config); startd runs tailscale auto after Wi-Fi once the boot is done (shell: startup)\n", savedNetworks)
	return nil
}

func tailscaleAutoCmd(ctx context.Context, env Env) error {
	out := env.out()
	if env.Tailscale == nil {
		fmt.Fprintln(out, "==> Tailscale: skipped (no tailscale service)")
		return nil
	}
	if env.Tailscale.Running() {
		v4, _, _ := env.Tailscale.IPs()
		fmt.Fprintf(out, "==> Tailscale: CONNECTED (%s)\n", v4)
		return nil
	}
	saved, err := loadTailscaleConfig(ctx, env)
	hasState := env.Tailscale.HasSavedState()
	if saved.Auto == "false" {
		fmt.Fprintln(out, "==> Tailscale: skipped (auto=false)")
		return nil
	}
	shouldStart := saved.Auto == "true"
	if !shouldStart && runtime.GOOS == "godeep" {
		shouldStart = saved.AuthKey != "" || hasState
	}
	if !shouldStart {
		reason := "not configured (run: tailscale save --hostname godeep-mac --authkey tskey-...)"
		if err != nil && !hasState {
			reason = "not configured (no saved config/state)"
		}
		fmt.Fprintf(out, "==> Tailscale: %s\n", reason)
		return nil
	}

	hostname := firstNonEmpty(saved.Hostname, defaultTailscaleHostname())
	if env.Net != nil {
		rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
		_, rerr := cap.Ready(rctx, env.Net)
		rcancel()
		if rerr != nil {
			fmt.Fprintf(out, "==> Tailscale: NOT connected (network not ready: %v)\n", rerr)
			return rerr
		}
	}

	uctx, ucancel := context.WithTimeout(ctx, 45*time.Second)
	defer ucancel()
	if err := env.Tailscale.Up(uctx, tailscale.Config{
		Hostname:   hostname,
		AuthKey:    saved.AuthKey,
		ControlURL: saved.ControlURL,
		Logf: func(format string, a ...any) {
			msg := fmt.Sprintf(format, a...)
			if strings.Contains(msg, "login.tailscale.com") || strings.Contains(msg, "http") || strings.Contains(msg, "AuthURL") {
				fmt.Fprintf(out, "tailscale: %s\n", msg)
			}
		},
	}); err != nil {
		fmt.Fprintf(out, "==> Tailscale: NOT connected (%v)\n", err)
		return err
	}
	v4, _, _ := env.Tailscale.IPs()
	fmt.Fprintf(out, "==> Tailscale: CONNECTED as %s (%s)\n", hostname, v4)
	return nil
}

func defaultTailscaleHostname() string {
	if runtime.GOOS == "godeep" {
		return "godeep-mac"
	}
	return "godeep-hosted"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
