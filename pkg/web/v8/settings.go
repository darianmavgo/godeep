package v8

import "godeep/pkg/web/v8/native"

// SettingsPackage and SettingsKey are where godeep.db keeps a Settings, as
// settings.ForPackage[Settings](st, SettingsPackage). Without one the defaults
// of DefaultTierConfig hold.
const (
	SettingsPackage = "godeep/pkg/web/v8"
	SettingsKey     = "tiers"
)

// Settings is what a user may change about the engine.
type Settings struct {
	NativeLoops bool `json:"native_loops"` // machine code for loops on numbers
}

// Apply returns cfg with s.
func (s Settings) Apply(cfg TierConfig) TierConfig {
	if cfg.NativeThreshold = 0; s.NativeLoops {
		cfg.NativeThreshold = native.Hot
	}
	return cfg
}
