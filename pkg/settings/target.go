package settings

import (
	"fmt"
	"runtime"
	"strings"
)

// Values can be kept for one platform, the way Go keeps code for one in
// foo_darwin.go or foo_linux_arm64.go. A row in the settings table is for
// every platform. A row in settings_for is for one target: a GOOS
// ("darwin", "godeep") or a GOOS/GOARCH pair ("darwin/arm64",
// "godeep/arm64"). A read picks the most specific row for the store's
// target: GOOS/GOARCH, then GOOS, then the shared row. Rows for other
// targets (other platforms, or ones that don't exist yet) are kept and
// ignored, as a Mac ignores _windows.go files, so one database can carry
// every platform's data without any of them breaking.

// Target is a platform: GOOS, and GOARCH unless it is for every
// architecture of that GOOS.
type Target struct {
	GOOS, GOARCH string
}

// Here is the platform this program runs on: godeep/arm64 on bare metal,
// darwin/arm64 for godeep-hosted on this Mac.
func Here() Target { return Target{runtime.GOOS, runtime.GOARCH} }

// String is "goos/goarch", or "goos" for every architecture.
func (t Target) String() string {
	if t.GOARCH == "" {
		return t.GOOS
	}
	return t.GOOS + "/" + t.GOARCH
}

// OS is the target for every architecture of t's GOOS.
func (t Target) OS() Target { return Target{GOOS: t.GOOS} }

// ParseTarget reads "darwin", "darwin/arm64" or "darwin_arm64" (the
// spelling of file suffixes and of ui_targets' columns).
func ParseTarget(s string) (Target, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	goos, goarch, slash := strings.Cut(strings.Replace(s, "_", "/", 1), "/")
	t := Target{goos, goarch}
	if !word(goos) || (slash && !word(goarch)) {
		return t, fmt.Errorf("settings: bad target %q (want goos or goos/goarch, like darwin/arm64)", s)
	}
	return t, nil
}

func word(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return s != ""
}

// Scope is which targets a namespace's values are written for when no
// target is named: what a plain Put, Delete or Replace touches.
type Scope int

const (
	// ForAll: one value for every platform (Wi-Fi networks, Bluetooth
	// bonds, environment, the focus lists). The default.
	ForAll Scope = iota
	// ForOS: a value per GOOS (the dev tool's variables: Parallels sizes
	// mean something on macOS only).
	ForOS
	// ForTarget: a value per GOOS/GOARCH (the focus timer, the native UI
	// apps' fields).
	ForTarget
)

// scopes are the namespaces that aren't ForAll. Shared rows written in
// them before they were scoped stay readable as the fallback, and are
// removed by a Delete or Replace of the same key from any target.
var scopes = map[string]Scope{
	DevBuild:       ForOS,
	FocusSession:   ForTarget,
	FocusConfig:    ForTarget,
	UITarget:       ForTarget,
	GoShareConfig:   ForTarget,
	GoShareTrusted:  ForTarget,
	TailscaleConfig: ForTarget,
}

// ScopeOf is ns's scope.
func ScopeOf(ns string) Scope { return scopes[ns] }

// writeTarget is the settings_for target a plain write in ns goes to on
// s's target; "" is the shared settings table.
func (s *Store) writeTarget(ns string) string {
	switch ScopeOf(ns) {
	case ForOS:
		return s.target.OS().String()
	case ForTarget:
		return s.target.String()
	}
	return ""
}
