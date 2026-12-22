package gooutside

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// SecretsRequest asks a trusted GoOutside peer for updated API keys and OAuth
// credentials (StreamSecrets = 12). Provider may be "antigravity", "claude",
// "grok", or "" for all known providers/secrets.
type SecretsRequest struct {
	Provider string `json:"provider,omitempty"`
}

// SecretItem is one timestamped secret entry transferred over StreamSecrets.
type SecretItem struct {
	Value   string    `json:"value"`
	Source  string    `json:"source,omitempty"`
	Updated time.Time `json:"updated"`
}

// SecretsBundle is returned by a trusted peer over StreamSecrets.
type SecretsBundle struct {
	Secrets map[string]SecretItem        `json:"secrets,omitempty"` // env name -> secret
	OAuth   map[string]map[string]any    `json:"oauth,omitempty"`   // provider -> oauth JSON
	Config  map[string]map[string]string `json:"config,omitempty"`  // provider -> key -> value
	Error   string                       `json:"error,omitempty"`
}

// FetchSecrets pulls updated credentials from a trusted GoOutside peer.
func (c *Client) FetchSecrets(ctx context.Context, req SecretsRequest) (SecretsBundle, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return SecretsBundle{}, err
	}
	if len(payload) > MaxJSONFrame {
		return SecretsBundle{}, fmt.Errorf("gooutside: secrets request %d bytes over limit", len(payload))
	}
	st, err := c.sess.OpenStream(ctx)
	if err != nil {
		return SecretsBundle{}, err
	}
	defer st.Close()
	if _, err := st.Write([]byte{StreamSecrets}); err != nil {
		return SecretsBundle{}, err
	}
	if err := binary.Write(st, binary.BigEndian, uint32(len(payload))); err != nil {
		return SecretsBundle{}, err
	}
	if _, err := st.Write(payload); err != nil {
		return SecretsBundle{}, err
	}
	_ = st.Close() // half-close write side

	var n uint32
	if err := binary.Read(st, binary.BigEndian, &n); err != nil {
		return SecretsBundle{}, err
	}
	if n > MaxJSONFrame {
		return SecretsBundle{}, fmt.Errorf("gooutside: secrets response %d bytes over limit", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(st, buf); err != nil {
		return SecretsBundle{}, err
	}
	var bundle SecretsBundle
	if err := json.Unmarshal(buf, &bundle); err != nil {
		return SecretsBundle{}, fmt.Errorf("gooutside: bad secrets bundle: %w", err)
	}
	if bundle.Error != "" {
		return SecretsBundle{}, errors.New(bundle.Error)
	}
	return bundle, nil
}

func serveSecrets(ctx context.Context, peer PeerInfo, st Stream, fn func(context.Context, PeerInfo, SecretsRequest) (SecretsBundle, error)) {
	writeBundle := func(b SecretsBundle) {
		raw, err := json.Marshal(b)
		if err != nil {
			return
		}
		_ = binary.Write(st, binary.BigEndian, uint32(len(raw)))
		_, _ = st.Write(raw)
	}
	var n uint32
	if err := binary.Read(st, binary.BigEndian, &n); err != nil {
		return
	}
	if n > MaxJSONFrame {
		writeBundle(SecretsBundle{Error: fmt.Sprintf("secrets request %d bytes over limit", n)})
		return
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(st, buf); err != nil {
		return
	}
	var req SecretsRequest
	if err := json.Unmarshal(buf, &req); err != nil {
		writeBundle(SecretsBundle{Error: fmt.Sprintf("invalid secrets request: %v", err)})
		return
	}
	if fn == nil {
		writeBundle(SecretsBundle{Error: "this peer does not serve secrets"})
		return
	}
	bundle, err := fn(ctx, peer, req)
	if err != nil {
		writeBundle(SecretsBundle{Error: err.Error()})
		return
	}
	writeBundle(bundle)
}
