package deskmode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"godeep/apps/keybind"
	"godeep/pkg/settings"
)

// row is a mode as stored. Seed is the hash of what the image wrote: while
// the rest still matches it nobody has edited the mode, and a newer image
// may replace it.
type row struct {
	Mode
	Seed string `json:"seed,omitempty"`
}

func hash(m Mode) string {
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// Seed writes the built-in modes that aren't stored, or are stored as an
// older image wrote them. Someone's edits stay.
func Seed(ctx context.Context, st *settings.Store) error {
	for _, name := range Names {
		if err := seed(ctx, st, name, false); err != nil {
			return err
		}
	}
	return nil
}

func seed(ctx context.Context, st *settings.Store, name string, force bool) error {
	m, err := Builtin(name)
	if err != nil {
		return err
	}
	var old row
	ok, err := st.Get(ctx, settings.DesktopModes, name, &old)
	if err != nil && !force {
		return nil // a row that doesn't parse is someone's; Load says so
	}
	want := hash(m)
	if ok && !force && (old.Seed == "" || old.Seed == want || hash(old.Mode) != old.Seed) {
		return nil
	}
	return st.Put(ctx, settings.DesktopModes, name, row{m, want})
}

// Reset puts a built-in mode back as the image has it.
func Reset(ctx context.Context, st *settings.Store, name string) error {
	return seed(ctx, st, name, true)
}

// Load reads a mode. st nil, or nothing stored: the built-in one.
func Load(ctx context.Context, st *settings.Store, name string) (Mode, error) {
	if st != nil {
		var r row
		ok, err := st.Get(ctx, settings.DesktopModes, name, &r)
		if err != nil {
			return Mode{}, err
		}
		if ok {
			if r.Name != name {
				return Mode{}, fmt.Errorf("mode %s: the row calls itself %q", name, r.Name)
			}
			return r.Mode, r.Check()
		}
	}
	return Builtin(name)
}

// List is every stored mode, or the built-in ones.
func List(ctx context.Context, st *settings.Store) ([]Mode, error) {
	var out []Mode
	if st != nil {
		items, err := st.List(ctx, settings.DesktopModes)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if m, err := Load(ctx, st, it.Key); err == nil {
				out = append(out, m)
			}
		}
	}
	if len(out) == 0 {
		for _, n := range Names {
			m, err := Builtin(n)
			if err != nil {
				return nil, err
			}
			out = append(out, m)
		}
	}
	return out, nil
}

// prefKey names the mode in use, in desktop.prefs.
const prefKey = "mode"

// Current is the name of the mode in use.
func Current(ctx context.Context, st *settings.Store) string {
	var name string
	if st != nil {
		if ok, err := st.Get(ctx, settings.DesktopPrefs, prefKey, &name); err == nil && ok && name != "" {
			return name
		}
	}
	return Default
}

// Switch makes name the mode in use and its keybinding profile the active
// one. Where that profile applies (this desktop, the host) stays as it was;
// nothing is written to the host's own files.
func Switch(ctx context.Context, st *settings.Store, name string) (Mode, error) {
	m, err := Load(ctx, st, name)
	if err != nil {
		return Mode{}, err
	}
	a, _, err := keybind.GetActive(ctx, st)
	if err != nil {
		return Mode{}, err
	}
	a.Profile = m.Profile
	if err := keybind.SetActive(ctx, st, a); err != nil {
		return Mode{}, err
	}
	return m, st.Put(ctx, settings.DesktopPrefs, prefKey, name)
}
