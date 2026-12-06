//go:build godeep

package sh

import (
	"context"
	"errors"

	"godeep/pkg/settings"
)

func readClaudeHostFile() ([]byte, error) {
	return nil, errors.New("claude auth import VOLUME:PATH")
}

func writeClaudeHostFile(map[string]any) error { return nil }

func claudeHostStores(context.Context) ([]*settings.Store, error) {
	return nil, errors.New("claude: no filesystem")
}
