package gomium

import (
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestModesCommands(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	run := func(st *settings.Store, args ...string) (string, error) {
		t.Helper()
		o, err := ParseCLIArgs(args)
		if err != nil || !o.AboutModes() {
			t.Fatalf("%v: %+v, %v", args, o, err)
		}
		var b strings.Builder
		err = RunModes(t.Context(), o, st, &b)
		return b.String(), err
	}
	for _, c := range []struct {
		arg  string
		want []string
	}{
		{"--modes", []string{"* gomium162", "chromium162", "native", "dev"}},
		{"--compare-modes", []string{"chromium162", "gomium162", "browser_identity.user_agent", "values differ"}},
		{"--compare-modes=dev,native", []string{"dev", "native", "cache.kept"}},
		{"--choose-mode=native", []string{"native is kept", "starts in gomium162"}},
		{"--modes", []string{"* gomium162"}},
		{"--mode-gaps", []string{"request.priority.image", "navigator.webdriver", "fixed"}},
	} {
		got, err := run(st, c.arg)
		if err != nil {
			t.Errorf("%s: %v", c.arg, err)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in\n%s", c.arg, w, got)
			}
		}
	}
	if _, err := run(st, "--choose-mode=none"); err == nil {
		t.Error("a mode that isn't there was chosen")
	}
	if _, err := run(nil, "--choose-mode=dev"); err == nil {
		t.Error("chosen without a place to keep it")
	}
	if got, err := run(nil, "--modes"); err != nil || !strings.Contains(got, "* gomium162") {
		t.Errorf("%s, %v", got, err)
	}
	for _, bad := range []string{"--mode", "--choose-mode=", "--compare-modes=a"} {
		if _, err := ParseCLIArgs([]string{bad}); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
}

// A session starts in gomium162, whatever was chosen, or in the mode of its own
// switch, with the values that the table has then.
func TestSessionMode(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := st.ChooseBrowserMode(t.Context(), "native"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Query(t.Context(), `UPDATE browser_settings SET value = '3' WHERE mode = 'gomium162' AND setting = 'connection.per_host'`, true); err != nil {
		t.Fatal(err)
	}
	for arg, want := range map[string]string{"": "gomium162", "dev": "dev", "chromium162": "chromium162"} {
		s, err := NewWebSession(t.Context(), &WebTermOptions{Mode: arg}, WebTermEnv{Store: st})
		if err != nil {
			t.Fatal(err)
		}
		if got := s.fetcher.Mode().Name; got != want {
			t.Errorf("--mode=%s: %s", arg, got)
		}
		if got := s.fetcher.Mode().Int("connection.per_host"); (got == 3) != (want == "gomium162") {
			t.Errorf("--mode=%s: %d connections to a host", arg, got)
		}
		s.Close()
	}
	if _, err := NewWebSession(t.Context(), &WebTermOptions{Mode: "none"}, WebTermEnv{}); err == nil {
		t.Error("a mode that isn't there")
	}
}
