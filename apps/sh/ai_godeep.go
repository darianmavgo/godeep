//go:build godeep

package sh

import "errors"

func readClaudeHostAPIKey() (string, string, error) {
	return "", "", errors.New("claude auth key KEY")
}

func readGrokHostKey() (string, string, error) {
	return "", "", errors.New("grok auth key KEY")
}

func readGrokHostOAuth() ([]byte, error) {
	return nil, errors.New("grok auth import VOLUME:PATH")
}
