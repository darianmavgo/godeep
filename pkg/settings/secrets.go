package settings

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Secrets holds API keys and tokens, one per key: an environment
// variable's name (ANTHROPIC_API_KEY, XAI_API_KEY, GEMINI_API_KEY, …), so
// a secret is found by the same name a program would look up in its
// environment. Value: Secret. The secrets view lists them without values.
// Kept like the dev SSH keys (dev.ssh): godev secrets imports the host's
// into the host's godeep.db, and from there into the image and GODEEPDATA.
const Secrets = "secrets"

// Secret is one stored secret.
type Secret struct {
	Value  string `json:"value"`
	Source string `json:"source,omitempty"` // where it came from: "secrets set", "env on omarchy", "image", …
}

// SecretInfo is a secret without its value.
type SecretInfo struct {
	Name, Source string
	Updated      time.Time
}

// KnownSecret is a secret godeep's programs use.
type KnownSecret struct {
	Name string // the environment variable's name
	For  string // who uses it
	Get  string // where to make one
}

// KnownSecrets are the secrets godeep's programs look for.
var KnownSecrets = []KnownSecret{
	{"ANTHROPIC_API_KEY", "claude", "https://console.anthropic.com/settings/keys"},
	{"XAI_API_KEY", "grok", "https://console.x.ai (API keys)"},
	{"GEMINI_API_KEY", "antigravity (Gemini)", "https://aistudio.google.com/apikey"},
	{"TS_AUTHKEY", "tailscale", "https://login.tailscale.com/admin/settings/keys"},
}

// Secret is the value of secret name.
func (s *Store) Secret(ctx context.Context, name string) (string, bool, error) {
	var v Secret
	ok, err := s.Get(ctx, Secrets, name, &v)
	if err != nil || !ok || v.Value == "" {
		return "", false, err
	}
	return v.Value, true, nil
}

// PutSecret stores secret name, saying where it came from.
func (s *Store) PutSecret(ctx context.Context, name, value, source string) error {
	return s.Put(ctx, Secrets, name, Secret{Value: value, Source: source})
}

// DeleteSecret forgets secret name.
func (s *Store) DeleteSecret(ctx context.Context, name string) error {
	return s.Delete(ctx, Secrets, name)
}

// SecretList is every stored secret, by name, without values.
func (s *Store) SecretList(ctx context.Context) ([]SecretInfo, error) {
	items, err := s.List(ctx, Secrets)
	if err != nil {
		return nil, err
	}
	var out []SecretInfo
	for _, it := range items {
		var v Secret
		if json.Unmarshal(it.Value, &v) != nil || v.Value == "" {
			continue
		}
		out = append(out, SecretInfo{Name: it.Key, Source: v.Source, Updated: it.Updated})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SecretCopy is a secret as it travels between databases (make secrets
// writes them into the image and onto GODEEPDATA): its value, where it
// came from and when it last changed.
type SecretCopy struct {
	Value   string    `json:"value"`
	Source  string    `json:"source,omitempty"`
	Updated time.Time `json:"updated"`
}

// ExportSecrets is every secret, with values, but for the key of the passwords.
func (s *Store) ExportSecrets(ctx context.Context) (map[string]SecretCopy, error) {
	items, err := s.List(ctx, Secrets)
	if err != nil {
		return nil, err
	}
	out := map[string]SecretCopy{}
	for _, it := range items {
		if it.Key == oldVaultKey {
			continue // of this machine's passwords
		}
		var v Secret
		if json.Unmarshal(it.Value, &v) == nil && v.Value != "" {
			out[it.Key] = SecretCopy{Value: v.Value, Source: v.Source, Updated: it.Updated}
		}
	}
	return out, nil
}

// MergeSecrets stores the secrets in m that s lacks or holds older
// versions of (a secret changed here since stays), marking their source
// with via. It returns the names it stored.
func (s *Store) MergeSecrets(ctx context.Context, m map[string]SecretCopy, via string) ([]string, error) {
	var stored []string
	for name, c := range m {
		if c.Value == "" || name == oldVaultKey {
			continue
		}
		it, ok, err := s.Lookup(ctx, Secrets, name)
		if err != nil {
			return stored, err
		}
		var cur Secret
		if ok && json.Unmarshal(it.Value, &cur) == nil && (cur.Value == c.Value || !it.Updated.Before(c.Updated)) {
			continue
		}
		src := c.Source
		if via != "" {
			src = strings.TrimSpace(src + " (" + via + ")")
		}
		if err := s.PutSecret(ctx, name, c.Value, src); err != nil {
			return stored, err
		}
		stored = append(stored, name)
	}
	sort.Strings(stored)
	return stored, nil
}
