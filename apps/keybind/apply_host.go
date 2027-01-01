//go:build !godeep

package keybind

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/winshell"
)

func defaultApplyTarget() string {
	if runtime.GOOS == "linux" && omarchyConfigDir() != "" {
		return TargetBoth
	}
	if runtime.GOOS == "windows" {
		return TargetBoth
	}
	return TargetGoDeep
}

// HostStatusNote summarizes the host desktop's keybinding file status.
func HostStatusNote() string {
	if runtime.GOOS == "windows" {
		st := winshell.Default().Status(context.Background())
		return fmt.Sprintf("Windows 11 host (GoDeep RegisterHotKey hooks running=%v; Alt+Space Launcher, Win+Shift+V Clipboard, Win+Alt+Q Quick Settings, Win+Alt+Y Tile, Win+Alt+Arrows Snap)", st.HooksRunning)
	}
	if runtime.GOOS != "linux" {
		return fmt.Sprintf("%s host (profiles apply to GoDeep desktop; host OS applier supports Windows 11 and Omarchy/Hyprland Linux)", runtime.GOOS)
	}
	path := omarchyBindingsPath()
	if path == "" {
		return "no Omarchy/Hyprland config directory found (~/.config/hypr)"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("Omarchy Hyprland (%s not present yet)", path)
	}
	if strings.HasPrefix(string(data), ManagedBanner) {
		return fmt.Sprintf("Omarchy Hyprland (%s managed by GoDeep)", path)
	}
	return fmt.Sprintf("Omarchy Hyprland (%s exists, not yet managed by GoDeep)", path)
}

// ApplyHost writes the profile to the host OS desktop (Windows 11 RegisterHotKey
// or Omarchy Hyprland Lua) so changes take effect immediately.
func ApplyHost(ctx context.Context, p Profile) (HostApplyResult, error) {
	if runtime.GOOS == "windows" {
		_, _ = winshell.Default().UpdateConfig(ctx, func(c *winshell.ShellConfig) {
			c.HotkeysEnabled = true
		})
		return HostApplyResult{
			Applied: true,
			Summary: fmt.Sprintf("host (Windows 11): activated profile %q (%d bindings) for GoDeep WinShell RegisterHotKey daemon hooks", p.Name, len(p.Bindings)),
		}, nil
	}
	if runtime.GOOS != "linux" {
		return HostApplyResult{
			Applied: false,
			Summary: fmt.Sprintf("host (%s): saved %q in godeep.db for GoDeep; host-OS keybinding writer currently targets Windows 11 and Omarchy/Hyprland Linux", runtime.GOOS, p.Name),
		}, nil
	}
	dir := omarchyConfigDir()
	if dir == "" {
		return HostApplyResult{}, fmt.Errorf("keybind: Omarchy/Hyprland config directory (~/.config/hypr) not found")
	}
	path := filepath.Join(dir, "bindings.lua")
	luaText := RenderOmarchyLua(p)

	// Back up an existing user-edited bindings.lua once before GoDeep takes over.
	if existing, err := os.ReadFile(path); err == nil && len(existing) > 0 {
		if !strings.HasPrefix(string(existing), ManagedBanner) {
			bak := fmt.Sprintf("%s.bak.%d", path, time.Now().Unix())
			if err := os.WriteFile(bak, existing, 0o644); err != nil {
				return HostApplyResult{}, fmt.Errorf("keybind: backup %s: %w", bak, err)
			}
		}
	}

	tmp := path + ".godeep.tmp"
	if err := os.WriteFile(tmp, []byte(luaText), 0o644); err != nil {
		return HostApplyResult{}, fmt.Errorf("keybind: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return HostApplyResult{}, fmt.Errorf("keybind: replace %s: %w", path, err)
	}

	reloaded := reloadHyprland(ctx)
	return HostApplyResult{
		Applied: true,
		Path:    path,
		Summary: fmt.Sprintf("host (Omarchy/Hyprland): wrote %s (%d bindings, %d unbinds)%s", path, len(p.Bindings), len(p.Unbinds), reloaded),
	}, nil
}

func reloadHyprland(ctx context.Context) string {
	hyprctl, err := exec.LookPath("hyprctl")
	if err != nil {
		return " (hyprctl not in PATH; reload Hyprland manually)"
	}
	out, err := exec.CommandContext(ctx, hyprctl, "reload", "config-only").CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Sprintf(" (hyprctl reload failed: %s)", msg)
	}
	errOut, _ := exec.CommandContext(ctx, hyprctl, "configerrors").CombinedOutput()
	if errs := strings.TrimSpace(string(errOut)); errs != "" {
		return fmt.Sprintf("; reloaded with config errors: %s", errs)
	}
	return "; reloaded Hyprland cleanly"
}

func omarchyConfigDir() string {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		cfg = filepath.Join(home, ".config")
	}
	dir := filepath.Join(cfg, "hypr")
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return dir
	}
	return ""
}

func omarchyBindingsPath() string {
	dir := omarchyConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "bindings.lua")
}

// DefaultDBPath returns GODEEPDATA's godeep.db when mounted (/mnt/godeepdata on
// Omarchy, /Volumes/GODEEPDATA on macOS) so native boots and the host share one
// database; otherwise falls back to the hosted user-data directory.
func DefaultDBPath() string {
	for _, root := range []string{"/mnt/godeepdata", "/Volumes/GODEEPDATA"} {
		if fi, err := os.Stat(filepath.Join(root, "godeep")); err == nil && fi.IsDir() {
			return filepath.Join(root, settings.File)
		}
	}
	return filepath.Join(hostdir.UserData(), settings.File)
}

// Main is the `godeep keybind ...` CLI entry point on host OSes.
func Main() {
	args := os.Args[1:]
	dbPath := DefaultDBPath()
	var filtered []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--db" && i+1 < len(args) {
			dbPath = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(args[i], "--db=") {
			dbPath = strings.TrimPrefix(args[i], "--db=")
			continue
		}
		filtered = append(filtered, args[i])
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "keybind: %v\n", err)
		os.Exit(1)
	}
	vol, err := hostdir.Open(filepath.Dir(dbPath))
	if err != nil {
		fmt.Fprintf(os.Stderr, "keybind: open %s: %v\n", filepath.Dir(dbPath), err)
		os.Exit(1)
	}
	defer vol.Close()
	st := settings.OpenFile(vol, filepath.Base(dbPath))
	if err := Run(context.Background(), st, os.Stdout, filtered); err != nil {
		fmt.Fprintf(os.Stderr, "keybind: %v\n", err)
		os.Exit(1)
	}
}
