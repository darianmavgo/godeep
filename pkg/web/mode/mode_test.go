package mode

import (
	"slices"
	"strings"
	"testing"
)

func TestBuiltin(t *testing.T) {
	b := Builtin()
	for _, p := range platforms {
		for _, m := range b.Modes {
			got, err := b.Mode(m.Name, p)
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range b.Keys {
				if _, ok := got.values[k.Name]; !ok {
					t.Errorf("%s on %s has no %s", m.Name, p, k.Name)
				}
			}
		}
	}
	for _, k := range b.Keys {
		if !slices.Contains([]string{"used", "partly", "not used yet", "fixed"}, k.Used) || k.Source == "" {
			t.Errorf("%+v", k)
		}
		if k.Used != "used" && k.Note == "" {
			t.Errorf("%s: %s, but not why", k.Name, k.Used)
		}
	}
	m, _ := b.Mode(Default, "windows")
	if got := m.UserAgent(); got != "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/162.0.0.0 Safari/537.36" {
		t.Error(got)
	}
	m, _ = b.Mode("native", "windows")
	if got := m.UserAgent(); got != "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36" {
		t.Error(got)
	}
}

// No mode says anything of its own about what is fixed.
func TestFixed(t *testing.T) {
	b := Builtin().Clone()
	if err := b.AddMode(Info{"mine", "dev", ""}); err != nil {
		t.Fatal(err)
	}
	for _, m := range b.Modes {
		for _, k := range []string{"gomium_identity.hosts", "navigator.webdriver", "navigator.webdriver@windows"} {
			if b.Set(m.Name, k, "false") == nil {
				t.Errorf("%s changed in %s", k, m.Name)
			}
		}
	}
	if _, err := Parse(Text() + "\nnavigator.webdriver\tfalse\n"); err == nil {
		t.Error("a file changed navigator.webdriver")
	}
}

func TestOwnModeAndCompare(t *testing.T) {
	b := Builtin().Clone()
	if err := b.AddMode(Info{"mine", "native", "a test"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Set("mine", "connection.per_host", "3"); err != nil {
		t.Fatal(err)
	}
	d, err := b.Compare("native", "mine", "linux")
	if err != nil || len(d) != 1 || d[0].Name != "connection.per_host" || d[0].A != "16" || d[0].B != "3" {
		t.Errorf("%+v, %v", d, err)
	}
	if d, _ := b.Compare("dev", "dev", "macos"); len(d) != 0 {
		t.Error(d)
	}
	if _, ok := Builtin().Values["mine"]; ok {
		t.Error("the built-in table changed")
	}
	if b.Set("mine", "no.such", "1") == nil || b.Set("mine", "client_hints.arch@beos", "1") == nil || b.AddMode(Info{Name: "orphan", Parent: "none"}) == nil {
		t.Error("nonsense was taken")
	}
	b.Modes[0].Parent = "mine"
	if _, err := b.Mode("mine", "linux"); err == nil {
		t.Error("a mode that is its own parent")
	}
}

// What a mode is made from is of one version, and so is its name.
func TestPinned(t *testing.T) {
	for name, version := range map[string]string{"chromium162": "162.0.8227.0", "googlechrome159": "159.0.8154.113"} {
		m, err := Builtin().Mode(name, "windows")
		if err != nil {
			t.Fatal(err)
		}
		if m.Get("compared_with.source") != version || m.Get("browser_identity.version") != version || !strings.Contains(m.Get("compared_with.binary"), version) {
			t.Errorf("%s: %q, %q, %q", name, m.Get("compared_with.source"), m.Get("browser_identity.version"), m.Get("compared_with.binary"))
		}
		if google := name == "googlechrome159"; google != m.Bool("media.h264") || google != m.Bool("media.aac") || google != (m.Get("browser_identity.brand") == "Google Chrome") {
			t.Errorf("%s has the other's formats or name", name)
		}
	}
	if Renamed("chromium") != "chromium162" || Renamed("native") != "native" {
		t.Error("the first name isn't carried over")
	}
	if d := Differences(); len(d) == 0 || d[0].Reference == "" {
		t.Error("nothing measured")
	}
}
