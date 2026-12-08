package gooutside

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"

	"godeep/pkg/settings"
)

// Identity is a persistent Ed25519 peer identity for GoOutside / GoShare.
type Identity struct {
	ID   string
	Pub  ed25519.PublicKey
	Priv ed25519.PrivateKey
}

type storedIdentity struct {
	Pub  string `json:"pub"`
	Priv string `json:"priv"`
}

// Fingerprint returns a short stable peer ID (16 lowercase hex chars of SHA-256(pub)).
func Fingerprint(pub ed25519.PublicKey) string {
	if len(pub) == 0 {
		return ""
	}
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// GenerateIdentity creates a fresh ephemeral Ed25519 Identity.
func GenerateIdentity() (Identity, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		ID:   Fingerprint(pub),
		Pub:  pub,
		Priv: priv,
	}, nil
}

// LoadOrCreateIdentity loads this device's Ed25519 identity from settings.GoShareConfig
// (key "identity"), or generates and persists one on first run.
func LoadOrCreateIdentity(ctx context.Context, st *settings.Store) (Identity, error) {
	if st != nil {
		var saved storedIdentity
		ok, err := st.Get(ctx, settings.GoShareConfig, "identity", &saved)
		if err == nil && ok && saved.Pub != "" && saved.Priv != "" {
			pub, err1 := hex.DecodeString(saved.Pub)
			priv, err2 := hex.DecodeString(saved.Priv)
			if err1 == nil && err2 == nil && len(pub) == ed25519.PublicKeySize && len(priv) == ed25519.PrivateKeySize {
				return Identity{
					ID:   Fingerprint(ed25519.PublicKey(pub)),
					Pub:  ed25519.PublicKey(pub),
					Priv: ed25519.PrivateKey(priv),
				}, nil
			}
		}
	}
	id, err := GenerateIdentity()
	if err != nil {
		return Identity{}, err
	}
	if st != nil {
		_ = st.Put(ctx, settings.GoShareConfig, "identity", storedIdentity{
			Pub:  hex.EncodeToString(id.Pub),
			Priv: hex.EncodeToString(id.Priv),
		})
	}
	return id, nil
}

// ShareServerTLSConfig builds a TLS 1.3 server config for GoShare/GoOutside peer
// connections: it presents id's Ed25519 certificate and requires any valid
// Ed25519 client certificate so the handler can authenticate the sender's key.
func ShareServerTLSConfig(id Identity) (*tls.Config, error) {
	if len(id.Priv) == 0 {
		return nil, errors.New("gooutside: empty server identity")
	}
	cert, err := makeSelfSignedCert(id.Priv, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{ALPN},
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			_, err := parseEd25519FromCerts(rawCerts)
			return err
		},
	}, nil
}

// PeerPubKeyFromTLS extracts the verified Ed25519 public key from a TLS connection state.
func PeerPubKeyFromTLS(cs tls.ConnectionState) (ed25519.PublicKey, error) {
	if len(cs.PeerCertificates) == 0 {
		return nil, errors.New("gooutside: peer presented no certificate")
	}
	pub, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("gooutside: peer key is not Ed25519")
	}
	return pub, nil
}

func parseEd25519FromCerts(rawCerts [][]byte) (ed25519.PublicKey, error) {
	if len(rawCerts) == 0 {
		return nil, errors.New("gooutside: missing peer certificate")
	}
	c, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return nil, fmt.Errorf("gooutside: bad peer cert: %w", err)
	}
	pub, ok := c.PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("gooutside: peer key is not Ed25519")
	}
	return pub, nil
}
