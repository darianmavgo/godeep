//go:build godeep

package focus

import (
	"context"
	"errors"
	"time"

	"godeep/pkg/settings"
)

// Applied is what ApplySystem did. On bare metal godeep is the whole
// computer: its own network (Guard) is the block, so there is nothing
// more to apply.
type Applied struct {
	Names, Addrs, Rules int
	Enabled             bool
	Exempt              []string
	Ended               bool
	Note                string
}

func (a Applied) Line() string { return a.Note }

func ApplySystem(context.Context, *settings.Store) (Applied, error) {
	return Applied{}, errors.New("focus: godeep's own network is the whole computer here; the block already holds")
}

// ApplyIfNeeded has nothing to do on bare metal: Guard is the block.
func ApplyIfNeeded(context.Context, *settings.Store) (string, error) { return "", nil }

func SystemInSync(context.Context, *settings.Store, Policy, time.Time) bool { return true }

func shouldApply(context.Context, *settings.Store, Policy, time.Time) bool { return false }
