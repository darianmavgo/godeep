// Package uitarget is what each native UI app is handed: the fields that
// differ between GoDeepUI.exe (Windows), godeep-ui (Omarchy) and GoDeep.app
// (macOS), kept as rows in godeep.db so the apps read them instead of
// hard-coding them (docs/os/NativeUIDuplication.md).
//
// Storage is the settings table's usual shape: namespace ui.target, one row
// per field, value {"<goos>_<goarch>": "…"}. The ui_targets view
// (pkg/settings migration 6) shows it as the table people read:
//
//	field            windows_amd64  windows_arm64  linux_amd64  linux_arm64  darwin_amd64  darwin_arm64
//	start_timeout_ms 15000          15000          15000        15000        15000         15000
//	daemon_dev_path  bin/windows-…  bin/windows-…  bin/linux-…  …
//
// Defaults are seeded with INSERT OR IGNORE, so a field someone edited
// (shell `settings set ui.target …`, or SQL) keeps its value; a field added
// in a newer godeep arrives on its next start.
package uitarget

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"

	"godeep/pkg/settings"
)

// Targets are the view's columns: every GOOS_GOARCH a native UI app is
// built for.
var Targets = []string{"windows_amd64", "windows_arm64", "linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64", "ios_arm64"}

// Current is the target this process runs on, as a column name.
func Current() string { return runtime.GOOS + "_" + runtime.GOARCH }

// Valid reports whether t is one of Targets.
func Valid(t string) bool {
	for _, x := range Targets {
		if x == t {
			return true
		}
	}
	return false
}

// Field is one row: its value on each target.
type Field map[string]string

// all is the same value on every target.
func all(v string) Field {
	f := Field{}
	for _, t := range Targets {
		f[t] = v
	}
	return f
}

// byOS is one value per OS, the same on both architectures.
func byOS(windows, linux, darwin, ios string) Field {
	f := Field{}
	for _, t := range Targets {
		switch {
		case strings.HasPrefix(t, "windows_"):
			f[t] = windows
		case strings.HasPrefix(t, "linux_"):
			f[t] = linux
		case strings.HasPrefix(t, "ios_"):
			f[t] = ios
		default:
			f[t] = darwin
		}
	}
	return f
}

// byTarget computes each column from its goos and goarch.
func byTarget(fn func(goos, goarch string) string) Field {
	f := Field{}
	for _, t := range Targets {
		goos, goarch, _ := strings.Cut(t, "_")
		f[t] = fn(goos, goarch)
	}
	return f
}

// Defaults are the rows a fresh godeep.db gets. Lists are comma-separated;
// a tray item is "label=page", or "label=!action" (quit).
func Defaults() map[string]Field {
	return map[string]Field{
		// The app and how it is built and installed.
		"ui_app":     byOS("GoDeepUI.exe", "godeep-ui", "GoDeep.app", "GoDeep.app"),
		"ui_toolkit": byOS("WPF (.NET 9)", "Qt Quick 6", "AppKit + SwiftUI", "SwiftUI (iOS 17+)"),
		"ui_source":  byOS("windows-app/", "linux-app/", "mac-app/", "ios-app/"),
		"ui_build":   byOS("godev winapp", "godev linuxapp", "godev macui", "godev ios"),
		"ui_install": byOS(`%LOCALAPPDATA%\Programs\GoDeep`, "/usr/bin (makepkg)", "/Applications", "Xcode / TestFlight"),

		// The daemon the app starts: where to find it, how to run it.
		"daemon_binary":    byOS("godeep.exe", "godeep", "godeep", "GoDeepCore.xcframework"),
		"daemon_beside_ui": byOS("godeep.exe", "godeep", "Contents/Helpers/godeep", "Frameworks/GoDeepCore.xcframework"),
		"daemon_dev_path": byTarget(func(goos, goarch string) string {
			if goos == "ios" {
				return fmt.Sprintf("bin/%s-%s/GoDeepCore.xcframework", goos, goarch)
			}
			exe := ""
			if goos == "windows" {
				exe = ".exe"
			}
			return fmt.Sprintf("bin/%s-%s/godeep%s", goos, goarch, exe)
		}),
		"daemon_args":      byOS("--tray", "--tray", "--tray", "in-process"),
		"daemon_bin_env":   byOS("GODEEP_BIN", "GODEEP_BIN", "GODEEP_BIN", "none"),
		"daemon_search":    byOS("env,beside,dev,path", "env,beside,dev,path", "env,beside,dev,path", "in-process"),
		"daemon_log":       byOS(`%LOCALAPPDATA%\GoDeep\daemon.log`, "$XDG_RUNTIME_DIR/godeep/daemon.log", "$TMPDIR/godeep/daemon.log", "$TMPDIR/godeep/daemon.log"),
		"daemon_host_dir":  byOS("%USERPROFILE%", "$HOME", "$HOME", "$HOME/Documents"),
		"start_timeout_ms": all("15000"),
		"poll_ms":          all("150"),

		// The channel between them.
		"control_channel": byOS(`\\.\pipe\godeep-<UserSID>`, "$XDG_RUNTIME_DIR/godeep/control.sock", "$TMPDIR/godeep/control.sock", "in-process AF_UNIX socketpair"),
		"single_instance": byOS(`mutex Local\GoDeepNativeUIWindow`, "ui.activate hand-off", "flock ui.lock + ui.activate", "iOS single-process app"),
		"settings_db": byOS(`%LOCALAPPDATA%\GoDeep\User Data\godeep\godeep.db`,
			"~/.config/GoDeep/User Data/godeep/godeep.db",
			"~/Library/Application Support/GoDeep/User Data/godeep/godeep.db",
			"$HOME/Library/Application Support/GoDeep/User Data/godeep/godeep.db"),

		// What the app shows.
		"tray_owner": byOS("daemon", "daemon", "app", "none"),
		"tray_menu":  all("Open GoDeep=hub,Shell=shell,Processes=procs,SQL=sql,Kernel Log=logs,Block or Allow a Site…=focus,Quit GoDeep=!quit"),
		"pages": byOS("hub,telemetry,logs,procs,goroutines,run,shell,commands,sql,settings,targets,files,goshare,devices,ports,volumes,features,focus",
			"hub,shell,files,procs,devices,logs,focus",
			"hub,telemetry,logs,procs,goroutines,run,shell,commands,sql,settings,targets,files,devices,ports,volumes,features,focus",
			"hub,shell,procs,sql,files,logs,settings"),
		"default_page": all("hub"),

		// The Focus page's one-click sites (focus.action block; each app
		// shows them as "+ site" buttons). Comma-separated, like a paste.
		"focus_presets": all("cnn.com,foxnews.com,x.com,reddit.com,youtube.com,news.ycombinator.com,instagram.com,facebook.com,tiktok.com"),
	}
}

// superseded are earlier defaults, by field. A row still holding one
// was never edited, so Seed moves it to today's default; an edited row
// is left alone. Append when a default changes.
var superseded = map[string][]Field{
	"tray_menu": {all("Open GoDeep=hub,Shell=shell,Processes=procs,SQL=sql,Kernel Log=logs,Quit GoDeep=!quit")},
	"pages": {
		byOS("hub,shell,procs,files,sql,focus,logs",
			"hub,shell,procs,logs",
			"hub,telemetry,logs,procs,goroutines,run,shell,commands,sql,settings,files,devices,ports,volumes,features,focus",
			"hub,shell,procs,sql,files,logs,settings"),
		byOS("hub,telemetry,logs,procs,goroutines,run,shell,commands,sql,settings,targets,files,devices,ports,volumes,features,focus",
			"hub,shell,procs,logs",
			"hub,telemetry,logs,procs,goroutines,run,shell,commands,sql,settings,targets,files,devices,ports,volumes,features,focus",
			"hub,shell,procs,sql,files,logs,settings"),
	},
}

// Seed adds the default rows st doesn't have yet and upgrades rows that
// still hold a superseded default. It never overwrites an edit. Each
// target's values are its own rows (settings_for, migration 7), so data
// for one target never touches another's.
func Seed(ctx context.Context, st *settings.Store) error {
	defs := Defaults()
	for _, target := range Targets {
		t, err := settings.ParseTarget(target)
		if err != nil {
			return err
		}
		ts := st.As(t)
		items := map[string]any{}
		for k, f := range defs {
			if v, ok := f[target]; ok {
				items[k] = v
			}
		}
		if err := ts.PutDefaults(ctx, settings.UITarget, items); err != nil {
			return err
		}
		if len(superseded) == 0 {
			continue
		}
		have, err := ts.List(ctx, settings.UITarget)
		if err != nil {
			return err
		}
		upgrade := map[string]any{}
		for _, it := range have {
			cur, ok := valueFor(it.Value, target)
			if !ok {
				continue
			}
			for _, old := range superseded[it.Key] {
				if o, ok := old[target]; ok && o == cur {
					upgrade[it.Key] = defs[it.Key][target]
				}
			}
		}
		if len(upgrade) > 0 {
			if err := ts.PutAll(ctx, settings.UITarget, upgrade); err != nil {
				return err
			}
		}
	}
	return nil
}

// valueFor reads a stored value for target: a JSON string (a target's
// own row), or a shared row from schema 6 holding every target's value
// as {"<goos>_<goarch>": "…"}.
func valueFor(raw json.RawMessage, target string) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var f Field
	if json.Unmarshal(raw, &f) == nil {
		v, ok := f[target]
		return v, ok
	}
	return "", false
}

// Column is target's column: field -> value, for every field that has one.
func Column(ctx context.Context, st *settings.Store, target string) (map[string]string, error) {
	if !Valid(target) {
		return nil, fmt.Errorf("uitarget: unknown target %q (want one of %s)", target, strings.Join(Targets, ", "))
	}
	t, err := settings.ParseTarget(target)
	if err != nil {
		return nil, err
	}
	items, err := st.As(t).List(ctx, settings.UITarget)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, it := range items {
		if v, ok := valueFor(it.Value, target); ok {
			out[it.Key] = v
		}
	}
	return out, nil
}

// Fields lists Defaults' field names, sorted (for docs and checks).
func Fields() []string {
	var out []string
	for k := range Defaults() {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
