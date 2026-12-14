// Package macdocs embeds the canonical SQLite MacBook Pro M1 Pro hardware
// inventory (docs/mac/hardware.db) so GoDeep OS, GoDeep App, and host tools
// all seed from the exact same SQLite source of truth.
package macdocs

import _ "embed"

// HardwareDB is the canonical SQLite database for the MacBook Pro M1 Pro
// (J316sAP / t6000) built-in hardware inventory.
//
//go:embed hardware.db
var HardwareDB []byte
