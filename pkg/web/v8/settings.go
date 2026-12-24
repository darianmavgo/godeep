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

	// WasmUnchecked leaves out what lets endless WebAssembly be ended
	// (third_party/wazero/README.godeep.md). Then it holds up the whole browser.
	WasmUnchecked bool `json:"wasm_unchecked,omitempty"`
}

// DefaultSettings are those of DefaultTierConfig.
func DefaultSettings() Settings {
	c := DefaultTierConfig()
	return Settings{NativeLoops: c.NativeThreshold > 0, WasmUnchecked: c.WasmUnchecked}
}

// Apply returns cfg with s.
func (s Settings) Apply(cfg TierConfig) TierConfig {
	if cfg.NativeThreshold = 0; s.NativeLoops {
		cfg.NativeThreshold = native.Hot
	}
	cfg.WasmUnchecked = s.WasmUnchecked
	return cfg
}
