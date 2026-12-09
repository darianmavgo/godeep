package settings

import "context"

// DefaultEnv holds the default OS environment variables initialized in
// godeep.db (the env namespace/view) so shells and Go apps agree on ~/,
// /Documents, XDG paths, and basic runtime settings.
var DefaultEnv = map[string]string{
	"HOME":              "/",
	"USER":              "godeep",
	"LOGNAME":           "godeep",
	"SHELL":             "/bin/sh",
	"TERM":              "xterm-256color",
	"PATH":              "/bin",
	"PWD":               "/",
	"TMPDIR":            "/ram/tmp",
	"DOCUMENTS":         "/Documents",
	"XDG_DOCUMENTS_DIR": "/Documents",
	"XDG_CONFIG_HOME":   "/GODEEPDATA/godeep",
	"XDG_DATA_HOME":     "/GODEEPDATA/godeep",
	"XDG_CACHE_HOME":    "/ram/cache",
	"EDITOR":            "edit",
	"LANG":              "en_US.UTF-8",
}

// DefaultPaths holds the standard virtual root directory mappings kept in
// godeep.db (the fs.paths namespace / fs_paths view).
var DefaultPaths = map[string]string{
	"Home":      "/",
	"Documents": "GODEEPDATA:/Documents",
}

const envSeededKey = "env_initialized"

// SeedDefaults ensures fs.paths has DefaultPaths and, on the first boot where
// env_initialized is not yet set, seeds DefaultEnv into the env namespace
// without overwriting any user-configured values.
func (s *Store) SeedDefaults(ctx context.Context) error {
	paths := make(map[string]any, len(DefaultPaths))
	for k, v := range DefaultPaths {
		paths[k] = v
	}
	if err := s.PutDefaults(ctx, PathsConfig, paths); err != nil {
		return err
	}
	var seeded bool
	ok, err := s.Get(ctx, PathsConfig, envSeededKey, &seeded)
	if err != nil {
		return err
	}
	if ok && seeded {
		return nil
	}
	defaults := make(map[string]any, len(DefaultEnv))
	for k, v := range DefaultEnv {
		defaults[k] = v
	}
	if err := s.PutDefaults(ctx, Env, defaults); err != nil {
		return err
	}
	return s.Put(ctx, PathsConfig, envSeededKey, true)
}
