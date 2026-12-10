package focus

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestSeedConfigAndViews(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))

	if err := SeedConfig(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Verify all ConfigTargets including godeep/arm64 have their defaults.
	for _, tgt := range ConfigTargets {
		want := DefaultConfig(tgt)
		ts := st.As(tgt)
		for k, w := range want {
			var got string
			ok, err := ts.Get(ctx, settings.FocusConfig, k, &got)
			if err != nil || !ok || got != w {
				t.Fatalf("%s %s = %q (ok=%v, err=%v), want %q", tgt, k, got, ok, err, w)
			}
		}
	}

	// Edit one value and confirm re-seeding preserves it.
	win := st.As(settings.Target{GOOS: "windows", GOARCH: "amd64"})
	if err := win.Put(ctx, settings.FocusConfig, "hosts_file", `D:\custom\hosts`); err != nil {
		t.Fatal(err)
	}
	if err := SeedConfig(ctx, st); err != nil {
		t.Fatal(err)
	}
	var custom string
	if ok, err := win.Get(ctx, settings.FocusConfig, "hosts_file", &custom); !ok || err != nil || custom != `D:\custom\hosts` {
		t.Fatalf("edited hosts_file overwritten: %q ok=%v err=%v", custom, ok, err)
	}

	// Verify focus_config, target_settings, and settings_by_target SQL views.
	res, err := st.Query(ctx, `SELECT setting, windows_amd64, linux_arm64, darwin_arm64, godeep_arm64 FROM focus_config WHERE setting IN ('hosts_file', 'enforcement') ORDER BY setting`, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("focus_config rows: %v", res.Rows)
	}
	if strings.Join(res.Rows[0], "|") != "enforcement|hosts+firewall|hosts+firewall|hosts+firewall|netstack" {
		t.Fatalf("focus_config enforcement row = %v", res.Rows[0])
	}
	if strings.Join(res.Rows[1], "|") != `hosts_file|D:\custom\hosts|/etc/hosts|/etc/hosts|` {
		t.Fatalf("focus_config hosts_file row = %v", res.Rows[1])
	}

	byTgt, err := st.Query(ctx, `SELECT count(*) FROM settings_by_target WHERE ns = 'focus.config' AND scope = 'os/arch' AND os = 'godeep' AND arch = 'arm64'`, false)
	if err != nil || len(byTgt.Rows) != 1 || byTgt.Rows[0][0] != "6" {
		t.Fatalf("settings_by_target godeep/arm64 count: %v %v", byTgt.Rows, err)
	}

	mat, err := st.Query(ctx, `SELECT godeep_arm64 FROM target_settings WHERE ns = 'focus.config' AND key = 'firewall'`, false)
	if err != nil || len(mat.Rows) != 1 || mat.Rows[0][0] != "cap.Net" {
		t.Fatalf("target_settings godeep_arm64 firewall = %v %v", mat.Rows, err)
	}
}

func TestLinuxFocusDefaultsUpgrade(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	old := st.As(settings.Target{GOOS: "linux", GOARCH: "arm64"})
	for k, v := range map[string]string{
		"enforcement": "hosts", "firewall": "none", "elevation": "sudo", "firewall_exempt": "none",
		"hosts_file": "/etc/hosts", "dns_flush": "resolvectl flush-caches",
	} {
		if err := old.Put(ctx, settings.FocusConfig, k, v); err != nil {
			t.Fatal(err)
		}
	}
	// A value someone set stays.
	if err := old.Put(ctx, settings.FocusConfig, "firewall", "ufw"); err != nil {
		t.Fatal(err)
	}
	if err := SeedConfig(ctx, st); err != nil {
		t.Fatal(err)
	}
	var got string
	if ok, err := old.Get(ctx, settings.FocusConfig, "firewall", &got); !ok || err != nil || got != "ufw" {
		t.Fatalf("firewall = %q ok=%v err=%v", got, ok, err)
	}
	if ok, err := old.Get(ctx, settings.FocusConfig, "enforcement", &got); !ok || err != nil || got != "hosts+firewall" {
		t.Fatalf("enforcement = %q ok=%v err=%v", got, ok, err)
	}
}

func TestConfiguredHostsPath(t *testing.T) {
	ctx := context.Background()
	if runtime.GOOS == "windows" {
		got := expandHostsPath(`%SystemRoot%\System32\drivers\etc\hosts`)
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = os.Getenv("WINDIR")
		}
		if root == "" {
			root = `C:\Windows`
		}
		want := filepath.Clean(filepath.Join(root, "System32", "drivers", "etc", "hosts"))
		if got != want {
			t.Fatalf("expandHostsPath = %q, want %q", got, want)
		}
	}

	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := st.Put(ctx, settings.FocusConfig, "hosts_file", `/tmp/custom-hosts`); err != nil {
		t.Fatal(err)
	}
	got := ConfiguredHostsPath(ctx, st)
	if runtime.GOOS == "windows" {
		if got != `\tmp\custom-hosts` {
			t.Fatalf("ConfiguredHostsPath = %q", got)
		}
	} else if got != "/tmp/custom-hosts" {
		t.Fatalf("ConfiguredHostsPath = %q", got)
	}
}
