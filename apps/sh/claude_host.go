//go:build !godeep

package sh

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func claudeCredentialsPath() (string, error) {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".claude")
	}
	return filepath.Join(dir, ".credentials.json"), nil
}

func readClaudeHostFile() ([]byte, error) {
	p, err := claudeCredentialsPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("claude auth import VOLUME:PATH (no Claude Code credentials file)")
	}
	return b, nil
}

// writeClaudeHostFile updates Claude Code's own credentials after a
// refresh. The refresh token works once; leaving the old one in that file
// would sign the official CLI out.
func writeClaudeHostFile(oauth map[string]any) error {
	p, err := claudeCredentialsPath()
	if err != nil {
		return err
	}
	doc := map[string]any{}
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &doc)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	doc["claudeAiOauth"] = oauth
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(p, b, 0o600)
}

// claudeHostStores is the hosted godeep.db and, when the Mac's partition
// is mounted, that one too. A running shell with volumes uses those instead.
func claudeHostStores(ctx context.Context) ([]*settings.Store, error) {
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return nil, err
	}
	out := []*settings.Store{settings.Open(vol)}
	if dir := macDataDir(); dir != "" {
		mac, err := hostdir.Open(dir)
		if err != nil {
			return nil, err
		}
		out = append(out, settings.Open(mac))
	}
	_ = ctx
	return out, nil
}

func macDataDir() string {
	if d := os.Getenv("GODEEP_MACDATA"); d == "off" {
		return ""
	} else if d != "" {
		if fi, err := os.Stat(filepath.Join(d, "godeep")); err == nil && fi.IsDir() {
			return d
		}
		return ""
	}
	for _, d := range []string{"/mnt/godeepdata", "/Volumes/GODEEPDATA"} {
		if fi, err := os.Stat(filepath.Join(d, "godeep")); err == nil && fi.IsDir() {
			return d
		}
	}
	return ""
}
