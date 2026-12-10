package focus

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"godeep/pkg/settings"
)

// ConfigTargets are the OS/architecture targets seeded in godeep.db under
// settings.FocusConfig so every platform's Focus behavior (hosts_file,
// enforcement, firewall, elevation, dns_flush, firewall_exempt) is visible
// side-by-side in focus_config and target_settings.
var ConfigTargets = []settings.Target{
	{GOOS: "windows", GOARCH: "amd64"},
	{GOOS: "windows", GOARCH: "arm64"},
	{GOOS: "linux", GOARCH: "amd64"},
	{GOOS: "linux", GOARCH: "arm64"},
	{GOOS: "darwin", GOARCH: "amd64"},
	{GOOS: "darwin", GOARCH: "arm64"},
	{GOOS: "ios", GOARCH: "arm64"},
	{GOOS: "godeep", GOARCH: "arm64"},
}

// DefaultConfig returns the default focus.config key/value pairs for target t.
func DefaultConfig(t settings.Target) map[string]string {
	switch t.GOOS {
	case "windows":
		return map[string]string{
			"hosts_file":      `%SystemRoot%\System32\drivers\etc\hosts`,
			"enforcement":     "hosts+firewall",
			"firewall":        "windows-defender",
			"elevation":       "uac",
			"dns_flush":       "ipconfig /flushdns",
			"firewall_exempt": "google.com,youtube.com,youtu.be,googlevideo.com,ytimg.com,gstatic.com,googleapis.com,gmail.com",
		}
	case "darwin":
		return map[string]string{
			"hosts_file":      "/etc/hosts",
			"enforcement":     "hosts+firewall",
			"firewall":        "pf-anchor",
			"elevation":       "osascript",
			"dns_flush":       "dscacheutil -flushcache; killall -HUP mDNSResponder",
			"firewall_exempt": "google.com,youtube.com,youtu.be,googlevideo.com,ytimg.com,gstatic.com,googleapis.com,gmail.com",
		}
	case "linux":
		return map[string]string{
			"hosts_file":      "/etc/hosts",
			"enforcement":     "hosts+firewall",
			"firewall":        "nftables",
			"elevation":       "pkexec",
			"dns_flush":       "resolvectl flush-caches",
			"firewall_exempt": "google.com,youtube.com,youtu.be,googlevideo.com,ytimg.com,gstatic.com,googleapis.com,gmail.com",
		}
	case "ios":
		return map[string]string{
			"hosts_file":      "",
			"enforcement":     "in-app",
			"firewall":        "none",
			"elevation":       "none",
			"dns_flush":       "none",
			"firewall_exempt": "none",
		}
	case "godeep":
		return map[string]string{
			"hosts_file":      "",
			"enforcement":     "netstack",
			"firewall":        "cap.Net",
			"elevation":       "none",
			"dns_flush":       "none",
			"firewall_exempt": "none",
		}
	default:
		return map[string]string{
			"hosts_file":      "/etc/hosts",
			"enforcement":     "hosts",
			"firewall":        "none",
			"elevation":       "none",
			"dns_flush":       "none",
			"firewall_exempt": "none",
		}
	}
}

// SeedConfig ensures st has default focus.config rows for every target in
// ConfigTargets without overwriting values the user edited. Once all defaults
// are present, subsequent calls only read ListTargets and perform zero writes.
func SeedConfig(ctx context.Context, st *settings.Store) error {
	if st == nil {
		return nil
	}
	existing, err := st.ListTargets(ctx, settings.FocusConfig)
	if err != nil {
		return err
	}
	have := make(map[string]map[string]bool, len(ConfigTargets))
	for _, it := range existing {
		m := have[it.Target]
		if m == nil {
			m = make(map[string]bool)
			have[it.Target] = m
		}
		m[it.Key] = true
	}
	for _, t := range ConfigTargets {
		defs := DefaultConfig(t)
		ts := have[t.String()]
		var missing map[string]any
		for k, v := range defs {
			if ts != nil && ts[k] {
				continue
			}
			if missing == nil {
				missing = make(map[string]any, len(defs))
			}
			missing[k] = v
		}
		if len(missing) > 0 {
			if err := st.As(t).PutDefaults(ctx, settings.FocusConfig, missing); err != nil {
				return err
			}
		}
	}
	return upgradeLinuxFocus(ctx, st)
}

// linuxFocusWas is the Linux focus.config this tree used to seed, and what
// replaced it when nftables landed. A row still holding the old text was
// never edited, so SeedConfig moves it. Anything else is left alone.
var linuxFocusWas = map[string][2]string{
	"enforcement":     {"hosts", "hosts+firewall"},
	"firewall":        {"none", "nftables"},
	"elevation":       {"sudo", "pkexec"},
	"firewall_exempt": {"none", "google.com,youtube.com,youtu.be,googlevideo.com,ytimg.com,gstatic.com,googleapis.com,gmail.com"},
}

func upgradeLinuxFocus(ctx context.Context, st *settings.Store) error {
	for _, arch := range []string{"amd64", "arm64"} {
		ts := st.As(settings.Target{GOOS: "linux", GOARCH: arch})
		for key, pair := range linuxFocusWas {
			var got string
			ok, err := ts.Get(ctx, settings.FocusConfig, key, &got)
			if err != nil {
				return err
			}
			if !ok || got != pair[0] {
				continue
			}
			if err := ts.Put(ctx, settings.FocusConfig, key, pair[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// ConfiguredHostsPath returns the active hosts_file setting from st's
// focus.config for st's target, expanding %SystemRoot% / %WINDIR% on Windows,
// or falls back to defaultHostsPath() when unset or empty.
func ConfiguredHostsPath(ctx context.Context, st *settings.Store) string {
	if st != nil {
		var raw string
		if ok, err := st.Get(ctx, settings.FocusConfig, "hosts_file", &raw); err == nil && ok {
			if p := expandHostsPath(raw); p != "" {
				return p
			}
		}
	}
	return defaultHostsPath()
}

func expandHostsPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = os.Getenv("WINDIR")
		}
		if root == "" {
			root = `C:\Windows`
		}
		p = replaceCaseInsensitive(p, "%SystemRoot%", root)
		p = replaceCaseInsensitive(p, "%WINDIR%", root)
		return filepath.Clean(p)
	}
	return p
}

func replaceCaseInsensitive(s, old, replacement string) string {
	if old == "" {
		return s
	}
	lower := strings.ToLower(s)
	lowerOld := strings.ToLower(old)
	var b strings.Builder
	i := 0
	for {
		idx := strings.Index(lower[i:], lowerOld)
		if idx < 0 {
			if i == 0 {
				return s
			}
			b.WriteString(s[i:])
			return b.String()
		}
		b.WriteString(s[i : i+idx])
		b.WriteString(replacement)
		i += idx + len(old)
	}
}
