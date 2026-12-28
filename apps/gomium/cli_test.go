package gomium

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseCLIArgs(t *testing.T) {
	o, err := ParseCLIArgs([]string{"--headless=new", "--window-size=1024,700", "--gui", "--timeout=250", "--screenshot", "example.com/api"})
	if err != nil {
		t.Fatal(err)
	}
	want := CLIOptions{Target: "example.com/api", Headless: true, Screenshot: "screenshot.png", Width: 1024, Height: 700, Sized: true, Scale: 1, Timeout: 250 * time.Millisecond, DebugPort: -1}
	if *o != want {
		t.Errorf("got %+v, want %+v", *o, want)
	}
	if o, err := ParseCLIArgs([]string{"--gui", "example.com"}); err != nil || o.Headless {
		t.Errorf("a page alone: %+v, %v", o, err)
	}
	for _, args := range [][]string{{"--window-size=9"}, {"--timeout=x"}, {"--force-device-scale-factor=0"}, {"a.com", "b.com"}} {
		if _, err := ParseCLIArgs(args); err == nil {
			t.Errorf("%q was taken", args)
		}
	}
	for _, tc := range []struct {
		args       []string
		wantMode   string
		wantTarget string
	}{
		{[]string{"Chromium162"}, "chromium162", ""},
		{[]string{"chromium162", "example.com"}, "chromium162", "example.com"},
		{[]string{"--mode", "Chromium162"}, "chromium162", ""},
		{[]string{"--mode=Chromium162", "example.com"}, "chromium162", "example.com"},
		{[]string{"--mode", "gomium162", "example.com"}, "gomium162", "example.com"},
	} {
		got, err := ParseCLIArgs(tc.args)
		if err != nil {
			t.Errorf("%q: %v", tc.args, err)
			continue
		}
		if got.Mode != tc.wantMode || got.Target != tc.wantTarget {
			t.Errorf("%q: mode=%q target=%q, want mode=%q target=%q", tc.args, got.Mode, got.Target, tc.wantMode, tc.wantTarget)
		}
	}
}

func TestHeadless(t *testing.T) {
	dir := t.TempDir()
	page, shot := filepath.Join(dir, "a.html"), filepath.Join(dir, "a.png")
	if err := os.WriteFile(page, []byte(`<!doctype html><title>A</title><p id=p>before</p><script>document.getElementById("p").textContent = "a < b"</script>`), 0o644); err != nil {
		t.Fatal(err)
	}
	o, err := ParseCLIArgs([]string{"--dump-dom", "--screenshot=" + shot, "--window-size=320,200", "--timeout=50", page})
	if err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if err := RunHeadless(context.Background(), o, WebTermEnv{Out: &out, Err: &errs}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, "<!DOCTYPE html><html><head>") || !strings.Contains(got, `<p id="p">a &lt; b</p>`) {
		t.Errorf("document: %s", got)
	}
	f, err := os.Open(shot)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := png.DecodeConfig(f)
	if err != nil || c.Width != 320 || c.Height != 200 {
		t.Errorf("picture %dx%d, %v", c.Width, c.Height, err)
	}
	if err := RunHeadless(context.Background(), &CLIOptions{Headless: true}, WebTermEnv{}); err == nil {
		t.Error("ran without a page")
	}
}
