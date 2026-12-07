// Command omarchystyle captures the running Omarchy desktop's look as a
// godeep style sheet (docs/os/StyleSheets.md): run it on Omarchy, in the
// session whose look you want.
//
//	go run ./tools/omarchystyle                 writes kernel/wm/styles/omarchy-THEME.gss
//	go run ./tools/omarchystyle -o -            prints it
//
// It reads the current theme (~/.local/state/omarchy/current), the user's
// foot and shell configuration and Hyprland's live options (hyprctl), and
// checks the sheet parses (kernel/style) before writing it.
package omarchystyle

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"godeep/kernel/style"
	"godeep/kernel/wm"
)

func Main() {
	home, _ := os.UserHomeDir()
	state := flag.String("state", filepath.Join(home, ".local/state/omarchy/current"), "Omarchy's current theme state")
	config := flag.String("config", filepath.Join(home, ".config"), "the user's configuration")
	out := flag.String("o", "", "output file (- for stdout; default kernel/wm/styles/omarchy-THEME.gss)")
	flag.Parse()
	if err := run(*state, *config, *out); err != nil {
		fmt.Fprintln(os.Stderr, "omarchystyle:", err)
		os.Exit(1)
	}
}

func run(state, config, out string) error {
	d := desktop{Date: time.Now().UTC().Format("2006-01-02"), Hypr: map[string]string{}, Foot: map[string]map[string]string{}}
	b, err := os.ReadFile(filepath.Join(state, "theme.name"))
	if err != nil {
		return fmt.Errorf("not an Omarchy session? %w", err)
	}
	d.Theme = strings.TrimSpace(string(b))
	if b, err := os.ReadFile("/usr/share/omarchy/version"); err == nil {
		d.Omarchy = strings.TrimSpace(string(b))
	}
	theme := filepath.Join(state, "theme")
	b, err = os.ReadFile(filepath.Join(theme, "colors.toml"))
	if err != nil {
		return err
	}
	ct, err := parseTOML(string(b))
	if err != nil {
		return fmt.Errorf("colors.toml: %w", err)
	}
	d.Colors = ct[""]
	if b, err := os.ReadFile(filepath.Join(theme, "shell.toml")); err == nil {
		if d.Shell, err = parseTOML(string(b)); err != nil {
			return fmt.Errorf("shell.toml: %w", err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(config, "omarchy/shell.json")); err == nil {
		var sj struct {
			Bar struct {
				Position string `json:"position"`
			} `json:"bar"`
		}
		if json.Unmarshal(b, &sj) == nil {
			d.BarPos = sj.Bar.Position
		}
	}
	// foot: the user's file, then the theme's colors over it (its include=)
	for _, f := range []string{filepath.Join(config, "foot/foot.ini"), filepath.Join(theme, "foot.ini")} {
		if b, err := os.ReadFile(f); err == nil {
			parseINI(d.Foot, string(b))
		}
	}
	if bg, err := os.Readlink(filepath.Join(state, "background")); err == nil {
		d.Background = filepath.Base(bg)
	}
	if v, err := exec.Command("hyprctl", "version").Output(); err == nil {
		d.Hyprland, _, _ = strings.Cut(strings.TrimSpace(string(v)), " built")
	}
	for _, o := range hyprOptions {
		v, err := exec.Command("hyprctl", "getoption", o).Output()
		if err != nil {
			return fmt.Errorf("hyprctl getoption %s: %v (run this inside the Hyprland session)", o, err)
		}
		d.Hypr[o] = string(v)
	}

	text, err := sheet(d)
	if err != nil {
		return err
	}
	s, err := style.Parse(text)
	if err != nil {
		return fmt.Errorf("the sheet doesn't parse (a bug here): %w\n%s", err, text)
	}
	_, notes, err := wm.FromSheet(s, 2)
	if err != nil {
		return err
	}
	if out == "-" {
		fmt.Print(text)
		return nil
	}
	if out == "" {
		out = filepath.Join("kernel/wm/styles", "omarchy-"+d.Theme+".gss")
	}
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", out)
	for _, n := range notes {
		fmt.Println("  godeep approximates:", n)
	}
	return nil
}
