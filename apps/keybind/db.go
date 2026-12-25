package keybind

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"godeep/pkg/settings"
)

// Seed ensures the built-in profiles exist in godeep.db without overwriting
// profiles the user has already saved or customized.
func Seed(ctx context.Context, st *settings.Store) error {
	if st == nil {
		return nil
	}
	for _, p := range BuiltinProfiles() {
		_, ok, err := st.Lookup(ctx, settings.KeybindProfiles, p.Name)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if err := p.Validate(); err != nil {
			return err
		}
		if err := st.Put(ctx, settings.KeybindProfiles, p.Name, p); err != nil {
			return err
		}
	}
	return nil
}

// Reset restores one built-in profile (or all built-ins when name == "") in godeep.db.
func Reset(ctx context.Context, st *settings.Store, name string) ([]string, error) {
	if st == nil {
		return nil, fmt.Errorf("keybind: no database")
	}
	var targets []Profile
	if name == "" {
		targets = BuiltinProfiles()
	} else {
		p, ok := Builtin(name)
		if !ok {
			return nil, fmt.Errorf("keybind: %q is not a built-in profile (built-ins: macos, omarchy)", name)
		}
		targets = []Profile{p}
	}
	var names []string
	for _, p := range targets {
		if err := p.Validate(); err != nil {
			return nil, err
		}
		if err := st.Put(ctx, settings.KeybindProfiles, p.Name, p); err != nil {
			return nil, err
		}
		names = append(names, p.Name)
	}
	return names, nil
}

// List returns all profiles stored in godeep.db, sorted by name.
func List(ctx context.Context, st *settings.Store) ([]Profile, error) {
	if st == nil {
		return BuiltinProfiles(), nil
	}
	items, err := st.List(ctx, settings.KeybindProfiles)
	if err != nil {
		return nil, err
	}
	out := make([]Profile, 0, len(items))
	for _, it := range items {
		var p Profile
		if err := json.Unmarshal(it.Value, &p); err != nil {
			continue
		}
		if p.Name == "" {
			p.Name = it.Key
		}
		out = append(out, upgraded(p))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Get loads one profile by name from godeep.db.
func Get(ctx context.Context, st *settings.Store, name string) (Profile, bool, error) {
	n, err := NormalizeName(name)
	if err != nil {
		return Profile{}, false, err
	}
	if st == nil {
		p, ok := Builtin(n)
		return p, ok, nil
	}
	var p Profile
	ok, err := st.Get(ctx, settings.KeybindProfiles, n, &p)
	if err != nil || !ok {
		return Profile{}, ok, err
	}
	if p.Name == "" {
		p.Name = n
	}
	return upgraded(p), true, nil
}

// Put validates and saves p into godeep.db.
func Put(ctx context.Context, st *settings.Store, p Profile) error {
	if st == nil {
		return fmt.Errorf("keybind: no database")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	return st.Put(ctx, settings.KeybindProfiles, p.Name, p)
}

// Delete removes a profile from godeep.db.
func Delete(ctx context.Context, st *settings.Store, name string) error {
	if st == nil {
		return fmt.Errorf("keybind: no database")
	}
	n, err := NormalizeName(name)
	if err != nil {
		return err
	}
	return st.Delete(ctx, settings.KeybindProfiles, n)
}

// GetActive reads the currently selected profile record from godeep.db.
func GetActive(ctx context.Context, st *settings.Store) (Active, bool, error) {
	if st == nil {
		return Active{Profile: DefaultProfile, Target: TargetGoDeep}, false, nil
	}
	var a Active
	ok, err := st.Get(ctx, settings.KeybindActive, ActiveKey, &a)
	if err != nil || !ok {
		return Active{}, ok, err
	}
	return a, true, nil
}

// SetActive writes the active profile record into godeep.db.
func SetActive(ctx context.Context, st *settings.Store, a Active) error {
	if st == nil {
		return fmt.Errorf("keybind: no database")
	}
	n, err := NormalizeName(a.Profile)
	if err != nil {
		return err
	}
	t, err := NormalizeTarget(a.Target)
	if err != nil {
		return err
	}
	a.Profile = n
	a.Target = t
	return st.Put(ctx, settings.KeybindActive, ActiveKey, a)
}

// ActiveProfile loads the active profile from godeep.db, falling back to
// DefaultProfile if none has been activated yet.
func ActiveProfile(ctx context.Context, st *settings.Store) (Profile, Active, error) {
	a, ok, err := GetActive(ctx, st)
	if err != nil {
		return Profile{}, Active{}, err
	}
	if !ok || a.Profile == "" {
		a = Active{Profile: DefaultProfile}
	}
	p, found, err := Get(ctx, st, a.Profile)
	if err != nil {
		return Profile{}, a, err
	}
	if !found {
		if bp, ok := Builtin(a.Profile); ok {
			return bp, a, nil
		}
		if bp, ok := Builtin(DefaultProfile); ok {
			return bp, Active{Profile: DefaultProfile}, nil
		}
		return Profile{}, a, fmt.Errorf("keybind: active profile %q not found", a.Profile)
	}
	return p, a, nil
}
