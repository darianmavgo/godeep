//go:build !godeep

package sh

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func readClaudeHostAPIKey() (string, string, error) {
	if v := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")); v != "" {
		return v, "env ANTHROPIC_API_KEY", nil
	}
	return "", "", errors.New("no ANTHROPIC_API_KEY")
}

func readGrokHostKey() (string, string, error) {
	for _, k := range []string{"XAI_API_KEY", "GROK_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v, "env " + k, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	for _, rel := range []string{
		filepath.Join(".grok", "user-settings.json"),
		filepath.Join(".config", "grok", "config.json"),
	} {
		p := filepath.Join(home, rel)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc map[string]any
		if json.Unmarshal(b, &doc) == nil {
			if k := firstString(doc, "apiKey", "api_key", "xaiApiKey", "xai_api_key"); k != "" {
				return k, p, nil
			}
		}
	}
	return "", "", errors.New("no Grok API key found in env or ~/.grok/user-settings.json")
}

func readGrokHostOAuth() ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	p := filepath.Join(home, ".grok", "auth.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("grok auth import VOLUME:PATH (no ~/.grok/auth.json)")
	}
	return b, nil
}
