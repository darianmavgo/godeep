package gooutside

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"time"

	"golang.org/x/crypto/ssh"
)

// ServerConfig configures gooutside server authentication and stream limits.
type ServerConfig struct {
	// AuthorizedKeys lists Ed25519 client public keys allowed to connect.
	// When non-empty, mTLS is enforced (tls.RequireAnyClientCert).
	AuthorizedKeys []ed25519.PublicKey
	// HostKey is the server's Ed25519 private key (ephemeral if nil).
	HostKey ed25519.PrivateKey
	// Host, if set, is what the server shows in place of HostKey, and may change.
	Host *HostCert
	// TLSConfig overrides ServerTLSConfigWith when already constructed (e.g. ShareServerTLSConfig).
	TLSConfig *tls.Config
	// MaxIncomingStreams caps concurrent bidirectional streams per connection
	// (default 64) to protect single-address-space kernels from OOM.
	MaxIncomingStreams int64
	// Spawn launches supervised goroutines for accepted sessions/streams.
	Spawn SpawnFunc
	// TransportName labels sessions accepted on this listener (default "quic").
	TransportName string
	// TailscaleLookup optionally resolves remote peer IPs to Tailscale peers.
	TailscaleLookup func(netip.Addr) (TailscalePeer, bool)
}

// ClientConfig configures gooutside client mTLS and server key pinning.
type ClientConfig struct {
	// ClientKey is the client's Ed25519 private key for mTLS (optional).
	ClientKey ed25519.PrivateKey
	// ServerKey pins the expected server Ed25519 public key (optional).
	ServerKey ed25519.PublicKey
}

func makeSelfSignedCert(priv ed25519.PrivateKey, extUsage x509.ExtKeyUsage) (tls.Certificate, error) {
	pub := priv.Public().(ed25519.PublicKey)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{extUsage},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, nil
}

// ServerTLSConfigWith builds a TLS 1.3 server config with optional Ed25519 mTLS.
func ServerTLSConfigWith(cfg ServerConfig) (*tls.Config, error) {
	priv := cfg.HostKey
	if priv == nil {
		var err error
		_, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
	}
	cert, err := makeSelfSignedCert(priv, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return nil, err
	}
	tc := &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{ALPN},
		MinVersion:   tls.VersionTLS13,
	}
	if cfg.Host != nil {
		tc.Certificates, tc.GetCertificate = nil, cfg.Host.get
	}
	if len(cfg.AuthorizedKeys) > 0 {
		allowed := append([]ed25519.PublicKey(nil), cfg.AuthorizedKeys...)
		tc.ClientAuth = tls.RequireAnyClientCert
		tc.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("gooutside: missing client certificate")
			}
			c, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("gooutside: bad client cert: %w", err)
			}
			pub, ok := c.PublicKey.(ed25519.PublicKey)
			if !ok {
				return errors.New("gooutside: client key is not Ed25519")
			}
			for _, k := range allowed {
				if bytes.Equal(pub, k) {
					return nil
				}
			}
			return errors.New("gooutside: unauthorized client key")
		}
	}
	return tc, nil
}

// ClientTLSConfigWith builds a TLS 1.3 client config with optional Ed25519
// mTLS client identity and optional server Ed25519 public key pinning.
func ClientTLSConfigWith(cfg ClientConfig) (*tls.Config, error) {
	tc := &tls.Config{
		InsecureSkipVerify: true, // raw Ed25519 key verification below
		NextProtos:         []string{ALPN},
		MinVersion:         tls.VersionTLS13,
	}
	if cfg.ClientKey != nil {
		cert, err := makeSelfSignedCert(cfg.ClientKey, x509.ExtKeyUsageClientAuth)
		if err != nil {
			return nil, err
		}
		tc.Certificates = []tls.Certificate{cert}
	}
	if cfg.ServerKey != nil {
		want := append(ed25519.PublicKey(nil), cfg.ServerKey...)
		tc.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("gooutside: missing server certificate")
			}
			c, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("gooutside: bad server cert: %w", err)
			}
			pub, ok := c.PublicKey.(ed25519.PublicKey)
			if !ok || !bytes.Equal(pub, want) {
				return errors.New("gooutside: server public key mismatch")
			}
			return nil
		}
	}
	return tc, nil
}

// ParseSSHAuthorizedKeys extracts Ed25519 public keys from an OpenSSH
// authorized_keys file (reusing godeep's SSH key infrastructure).
func ParseSSHAuthorizedKeys(data []byte) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	rest := data
	for len(bytes.TrimSpace(rest)) > 0 {
		pub, _, _, next, err := ssh.ParseAuthorizedKey(rest)
		if err != nil {
			return nil, err
		}
		if cp, ok := pub.(ssh.CryptoPublicKey); ok {
			if ed, ok := cp.CryptoPublicKey().(ed25519.PublicKey); ok {
				keys = append(keys, ed)
			}
		}
		rest = next
	}
	return keys, nil
}

// ParseSSHPrivateKey extracts an Ed25519 private key from an OpenSSH private
// key file (e.g. bin/ssh/id_ed25519).
func ParseSSHPrivateKey(pemBytes []byte) (ed25519.PrivateKey, error) {
	raw, err := ssh.ParseRawPrivateKey(pemBytes)
	if err != nil {
		return nil, err
	}
	switch k := raw.(type) {
	case *ed25519.PrivateKey:
		return *k, nil
	case ed25519.PrivateKey:
		return k, nil
	default:
		return nil, fmt.Errorf("gooutside: expected Ed25519 private key, got %T", raw)
	}
}
