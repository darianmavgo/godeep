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

func readAntigravityHostOAuth() ([]byte, error) {
	return nil, errors.New("antigravity auth import VOLUME:PATH")
}

func writeAntigravityHostOAuth(map[string]any) error { return nil }

func readAntigravityHostKey() (string, string, error) {
	return "", "", errors.New("antigravity auth key KEY")
}
