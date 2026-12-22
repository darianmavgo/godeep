//go:build godeep

package kernel

import (
	"context"
	"errors"

	"godeep/pkg/gooutside"
)

func hostAgentAvailable() bool { return false }

func runHostAgent(_ context.Context, _ gooutside.AgentRequest, _ func(gooutside.AgentEvent) error) error {
	return errors.New("agent bridge requires a hosted godeep peer with agy installed")
}
