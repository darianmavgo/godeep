package kernel

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"time"

	"godeep/apps/sh"
	"godeep/pkg/gooutside"
	"godeep/pkg/settings"
)

// peerCanFetchSecrets enforces that only an authenticated peer (Ed25519 mTLS
// client cert, same-user Tailscale peer, or loopback) may read credentials
// over StreamSecrets.
func peerCanFetchSecrets(peer gooutside.PeerInfo) bool {
	if len(peer.PubKey) > 0 {
		return true
	}
	if peer.Tailscale != nil && peer.Tailscale.SameUser {
		return true
	}
	host := peer.Addr
	if h, _, err := net.SplitHostPort(peer.Addr); err == nil {
		host = h
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil && ip.IsLoopback() {
		return true
	}
	return false
}

func serveGoOutsideSecrets(ctx context.Context, env sh.Env, peer gooutside.PeerInfo, req gooutside.SecretsRequest) (gooutside.SecretsBundle, error) {
	if !peerCanFetchSecrets(peer) {
		return gooutside.SecretsBundle{}, errors.New("secrets fetch requires mTLS client key (GOOUTSIDE_KEY) or same-user Tailscale")
	}
	if env.FS == nil {
		return gooutside.SecretsBundle{}, errors.New("peer has no filesystem for godeep.db")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return gooutside.SecretsBundle{}, errors.New("peer has no GODEEPDATA volume")
	}
	st := settings.Open(vol)

	prov := normalizeSecretsProvider(req.Provider)
	bundle := gooutside.SecretsBundle{
		Secrets: map[string]gooutside.SecretItem{},
		OAuth:   map[string]map[string]any{},
		Config:  map[string]map[string]string{},
	}

	allSec, err := st.ExportSecrets(ctx)
	if err == nil {
		for name, cp := range allSec {
			if prov != "" && !secretMatchesProvider(name, prov) {
				continue
			}
			bundle.Secrets[name] = gooutside.SecretItem{
				Value:   cp.Value,
				Source:  cp.Source,
				Updated: cp.Updated,
			}
		}
	}
	// On a hosted peer, also expose known API keys set in the host's process env.
	if runtime.GOOS != "godeep" {
		now := time.Now().UTC()
		for _, k := range settings.KnownSecrets {
			if prov != "" && !secretMatchesProvider(k.Name, prov) {
				continue
			}
			if _, exists := bundle.Secrets[k.Name]; exists {
				continue
			}
			if v := strings.TrimSpace(os.Getenv(k.Name)); v != "" {
				bundle.Secrets[k.Name] = gooutside.SecretItem{
					Value:   v,
					Source:  "peer env",
					Updated: now,
				}
			}
		}
	}

	type provSpec struct {
		name       string
		ns         string
		configKeys []string
	}
	specs := []provSpec{
		{"antigravity", settings.Antigravity, []string{"api_key", "oauth_client_id", "project", "model", "base_url"}},
		{"claude", settings.Claude, []string{"api_key", "model", "base_url"}},
		{"grok", settings.Grok, []string{"api_key", "model", "base_url"}},
	}
	for _, sp := range specs {
		if prov != "" && prov != sp.name {
			continue
		}
		var oauth map[string]any
		if ok, err := st.Get(ctx, sp.ns, "oauth", &oauth); err == nil && ok && len(oauth) > 0 {
			bundle.OAuth[sp.name] = oauth
		}
		cfg := map[string]string{}
		for _, k := range sp.configKeys {
			var v string
			if ok, err := st.Get(ctx, sp.ns, k, &v); err == nil && ok && v != "" {
				cfg[k] = v
			}
		}
		if len(cfg) > 0 {
			bundle.Config[sp.name] = cfg
		}
	}
	return bundle, nil
}

func normalizeSecretsProvider(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "all":
		return ""
	case "agy", "antigravity", "gemini", "google":
		return "antigravity"
	case "claude", "anthropic":
		return "claude"
	case "grok", "xai":
		return "grok"
	default:
		return strings.ToLower(strings.TrimSpace(p))
	}
}

func secretMatchesProvider(secretName, prov string) bool {
	switch prov {
	case "antigravity":
		return secretName == "GEMINI_API_KEY" || secretName == "GOOGLE_API_KEY" ||
			secretName == "ANTIGRAVITY_API_KEY" || secretName == "GOOGLE_OAUTH_CLIENT_SECRET"
	case "claude":
		return secretName == "ANTHROPIC_API_KEY"
	case "grok":
		return secretName == "XAI_API_KEY" || secretName == "GROK_API_KEY"
	default:
		return true
	}
}
