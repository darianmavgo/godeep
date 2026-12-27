//go:build !windows

// Package clock tells the time as finely as the machine knows it, for the developer
// tools: what a server on the same machine answers takes less than a step of time.Now.
package clock

import "time"

// Now is the time now.
func Now() time.Time { return time.Now() }
