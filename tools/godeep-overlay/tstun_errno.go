//go:build godeep

package tstun

import (
	"fmt"
	"syscall"
)

// ErrInjectionQueueFull works around upstream tailscale.com/net/tstun naming
// its tamago file wrap_injection_errno_plan9.go (excluded on non-plan9 GOOS).
var ErrInjectionQueueFull = fmt.Errorf("injection queue full: %w", syscall.ENOBUFS)
