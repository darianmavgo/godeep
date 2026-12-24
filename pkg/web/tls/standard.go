package tls

import (
	"crypto/tls"
	"errors"
)

// Like is conf for this package. It has what a client that checks servers may
// be set to; a setting that this package would leave out is an error, so that
// no check goes missing.
func Like(conf *tls.Config) (*Config, error) {
	if conf == nil {
		return &Config{}, nil
	}
	if len(conf.Certificates) > 0 || conf.GetClientCertificate != nil || conf.ClientSessionCache != nil || conf.VerifyConnection != nil ||
		len(conf.CipherSuites) > 0 || len(conf.CurvePreferences) > 0 || conf.Renegotiation != tls.RenegotiateNever || conf.EncryptedClientHelloConfigList != nil ||
		conf.MinVersion > tls.VersionTLS12 || conf.MaxVersion != 0 && conf.MaxVersion != tls.VersionTLS13 {
		return nil, errors.New("tls: a setting of crypto/tls that Chromium's hello doesn't have")
	}
	return &Config{Rand: conf.Rand, Time: conf.Time, RootCAs: conf.RootCAs, NextProtos: conf.NextProtos, ServerName: conf.ServerName,
		InsecureSkipVerify: conf.InsecureSkipVerify, VerifyPeerCertificate: conf.VerifyPeerCertificate, KeyLogWriter: conf.KeyLogWriter}, nil
}

// Standard is c's state for net/http.
func (c *Conn) Standard() tls.ConnectionState {
	s := c.ConnectionState()
	return tls.ConnectionState{Version: s.Version, HandshakeComplete: s.HandshakeComplete, DidResume: s.DidResume, CipherSuite: s.CipherSuite,
		CurveID: tls.CurveID(s.CurveID), NegotiatedProtocol: s.NegotiatedProtocol, NegotiatedProtocolIsMutual: true, ServerName: s.ServerName,
		PeerCertificates: s.PeerCertificates, VerifiedChains: s.VerifiedChains, SignedCertificateTimestamps: s.SignedCertificateTimestamps,
		OCSPResponse: s.OCSPResponse, TLSUnique: s.TLSUnique, ECHAccepted: s.ECHAccepted, HelloRetryRequest: s.HelloRetryRequest}
}

// Standard is q's state for quic-go.
func (q *QUICConn) Standard() tls.ConnectionState { return q.conn.Standard() }
