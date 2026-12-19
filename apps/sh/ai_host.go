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

func antigravityOAuthPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv("GEMINI_OAUTH_CREDS")); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "oauth_creds.json"), nil
}

func readAntigravityHostOAuth() ([]byte, error) {
	p, err := antigravityOAuthPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("antigravity auth import VOLUME:PATH (no ~/.gemini/oauth_creds.json)")
	}
	return b, nil
}

func writeAntigravityHostOAuth(oauth map[string]any) error {
	p, err := antigravityOAuthPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); err != nil {
		return nil // only update host file if the user already had one
	}
	b, err := json.MarshalIndent(oauth, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(p, b, 0o600)
}

func readAntigravityHostKey() (string, string, error) {
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v, "env " + k, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	for _, rel := range []string{
		filepath.Join(".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(".gemini", "settings.json"),
	} {
		p := filepath.Join(home, rel)
		if b, err := os.ReadFile(p); err == nil {
			var doc map[string]any
			if json.Unmarshal(b, &doc) == nil {
				if k := firstString(doc, "apiKey", "api_key", "geminiApiKey", "gemini_api_key"); k != "" {
					return k, p, nil
				}
			}
		}
	}
	return "", "", errors.New("no Gemini/Antigravity API key found in env or ~/.gemini/settings.json")
}
