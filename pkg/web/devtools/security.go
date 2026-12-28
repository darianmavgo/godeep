package devtools

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	wiretls "github.com/darianmavgo/gomium/web/tls"
)

// Security: how the page came, and with which certificate, as Chromium's
// chrome/browser/devtools/protocol/security_handler.cc.

func init() { Register("Security", newSecurity) }

type security struct {
	s  *Session
	on bool
}

func newSecurity(s *Session) Part {
	n := &security{s: s}
	return Part{
		Commands: Commands{
			"enable": func(*Call) (any, error) {
				if !n.on {
					n.on = true
					n.tell()
				}
				return nil, nil
			},
			"disable":                      func(*Call) (any, error) { n.on = false; return nil, nil },
			"setIgnoreCertificateErrors":   n.ignore,
			"setOverrideCertificateErrors": n.override,
			"handleCertificateError":       n.decide,
		},
		Page: func(*content.Page) { n.tell() },
	}
}

func (n *security) tell() {
	if n.on {
		n.s.Event("Security.visibleSecurityStateChanged", map[string]any{"visibleSecurityState": securityOf(n.s.page)})
	}
}

var errCertificates = errors.New("Gomium has no way around certificate errors")

// ignore would have the tab take any certificate, which nothing in Gomium does.
func (n *security) ignore(c *Call) (any, error) {
	var a struct{ Ignore bool }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.Ignore {
		return nil, errCertificates
	}
	return nil, nil
}

// override would have the client decide about each certificate.
func (n *security) override(c *Call) (any, error) {
	var a struct{ Override bool }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.Override && !n.on {
		return nil, errors.New("Security domain not enabled")
	}
	if a.Override {
		return nil, errCertificates
	}
	return nil, nil
}

// decide has nothing to decide: no certificateError was ever sent.
func (n *security) decide(c *Call) (any, error) {
	var a struct{ EventID int }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("Unknown event id: %d", a.EventID)
}

// securityOf is Security.VisibleSecurityState of p.
func securityOf(p *content.Page) map[string]any {
	issues := []string{}
	if p == nil {
		return map[string]any{"securityState": "neutral", "securityStateIssueIds": append(issues, "scheme-is-not-cryptographic")}
	}
	scheme := fetch.SchemeOf(p.URL)
	secret := scheme == "https"
	if !secret {
		if !trustworthy(p.URL) {
			issues = append(issues, "insecure-origin")
		}
		issues = append(issues, "scheme-is-not-cryptographic")
	}
	if p.Failure != nil {
		issues = append(issues, "is-error-page")
	}
	out := map[string]any{}
	var chain []*x509.Certificate
	var state *tls.ConnectionState
	quic, bad := false, fetch.CertErrorCode(p.Failure)
	if bad != "" {
		chain = refusedChain(p.Failure)
	} else if a := p.Answer(); a != nil && a.TLS != nil && secret && p.Failure == nil {
		state, chain, quic = a.TLS, chainOf(a.TLS), a.Protocol == "h3"
	}
	level := "neutral"
	switch {
	case bad != "":
		level = "insecure-broken"
	case scheme == "data":
		level = "insecure"
	case !secret && p.Failure == nil && !trustworthy(p.URL):
		level = "insecure"
	case secret && len(chain) > 0 && !hasSHA1(chain):
		level = "secure"
	}
	if len(chain) > 0 {
		if len(chain[0].DNSNames)+len(chain[0].IPAddresses) == 0 {
			issues = append(issues, "cert-missing-subject-alt-name")
		}
		out["certificateSecurityState"] = certificateState(state, chain, quic, bad)
	}
	out["securityState"], out["securityStateIssueIds"] = level, issues
	return out
}

// trustworthy is network::IsUrlPotentiallyTrustworthy.
func trustworthy(address string) bool {
	if in, ok := strings.CutPrefix(address, "blob:"); ok {
		return trustworthy(in)
	}
	switch fetch.SchemeOf(address) {
	case "about", "data":
		return true
	}
	return fetch.SecureContext(address)
}

// chainOf are the certificates from the server's to the one that the system trusts.
func chainOf(s *tls.ConnectionState) []*x509.Certificate {
	if len(s.VerifiedChains) > 0 {
		return s.VerifiedChains[0]
	}
	return s.PeerCertificates
}

// refusedChain are the certificates that err is about, the server's first.
func refusedChain(err error) []*x509.Certificate {
	var (
		all     *tls.CertificateVerificationError
		name    x509.HostnameError
		unknown x509.UnknownAuthorityError
		invalid x509.CertificateInvalidError
		one     *x509.Certificate
	)
	switch {
	case errors.As(err, &all) && len(all.UnverifiedCertificates) > 0:
		return all.UnverifiedCertificates
	case errors.As(err, &name):
		one = name.Certificate
	case errors.As(err, &unknown):
		one = unknown.Cert
	case errors.As(err, &invalid):
		one = invalid.Cert
	}
	if one == nil {
		return nil
	}
	return []*x509.Certificate{one}
}

func hasSHA1(chain []*x509.Certificate) bool {
	for i, c := range chain {
		if i > 0 && i == len(chain)-1 {
			break // nobody checks the signature of what is trusted anyway
		}
		switch c.SignatureAlgorithm {
		case x509.SHA1WithRSA, x509.ECDSAWithSHA1, x509.DSAWithSHA1:
			return true
		}
	}
	return false
}

// certificateState is Security.CertificateSecurityState. Of a connection that ended
// at its certificate Go tells only that, so state is nil and its fields are empty.
func certificateState(state *tls.ConnectionState, chain []*x509.Certificate, quic bool, bad string) map[string]any {
	l := []string{}
	for _, c := range chain {
		l = append(l, base64.StdEncoding.EncodeToString(c.Raw))
	}
	m := connectionState(state, quic)
	m["certificate"] = l
	m["subjectName"], m["issuer"] = chain[0].Subject.CommonName, chain[0].Issuer.CommonName
	m["validFrom"], m["validTo"] = chain[0].NotBefore.Unix(), chain[0].NotAfter.Unix()
	m["certificateHasSha1Signature"] = hasSHA1(chain)
	m["certificateHasWeakSignature"] = false // Go refuses MD5 and older
	oldProtocol := state != nil && state.Version < tls.VersionTLS12
	oldExchange, oldCipher := m["keyExchange"] == "RSA", m["mac"] != nil
	m["obsoleteSslProtocol"], m["obsoleteSslKeyExchange"], m["obsoleteSslCipher"], m["obsoleteSslSignature"] = oldProtocol, oldExchange, oldCipher, false
	m["modernSSL"] = !oldProtocol && !oldExchange && !oldCipher
	if bad != "" {
		m["certificateNetworkError"] = "net::" + strings.TrimPrefix(bad, "NET::")
	}
	return m
}

// SecurityDetails is Network.SecurityDetails of the connection that r came over, or
// nil if it had no certificate.
func SecurityDetails(r *fetch.Response) map[string]any {
	if r == nil {
		return nil
	}
	return securityDetails(r.TLS, r.Protocol)
}

func securityDetails(s *tls.ConnectionState, protocol string) map[string]any {
	if s == nil || len(s.PeerCertificates) == 0 {
		return nil
	}
	c := s.PeerCertificates[0]
	m := connectionState(s, protocol == "h3")
	names := append([]string{}, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	m["certificateId"], m["sanList"] = 0, names
	m["subjectName"], m["issuer"] = c.Subject.CommonName, c.Issuer.CommonName
	m["validFrom"], m["validTo"] = c.NotBefore.Unix(), c.NotAfter.Unix()
	m["signedCertificateTimestampList"], m["certificateTransparencyCompliance"] = []any{}, "unknown"
	m["encryptedClientHello"] = s.ECHAccepted
	if a := wiretls.SignedWith(s); a != 0 {
		m["serverSignatureAlgorithm"] = int(a)
	}
	return m
}

// connectionState has what CertificateSecurityState and SecurityDetails both say of
// a connection, in the words of net/ssl/ssl_cipher_suite_names.cc.
func connectionState(s *tls.ConnectionState, quic bool) map[string]any {
	m := map[string]any{"protocol": "", "keyExchange": "", "cipher": ""}
	if s == nil {
		return m
	}
	m["protocol"] = tls.VersionName(s.Version)
	if quic {
		m["protocol"] = "QUIC"
	}
	var mac string
	if m["keyExchange"], m["cipher"], mac = cipherNames(tls.CipherSuiteName(s.CipherSuite)); mac != "" {
		m["mac"] = mac
	}
	if name := strings.Replace(s.CurveID.String(), "CurveP", "P-", 1); s.CurveID != 0 {
		m["keyExchangeGroup"] = name
	}
	return m
}

// cipherNames takes a name such as TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA apart. The mac
// is "" for ciphers that need none.
func cipherNames(suite string) (exchange, cipher, mac string) {
	cipher = strings.TrimPrefix(suite, "TLS_")
	if a, b, ok := strings.Cut(cipher, "_WITH_"); ok {
		exchange, cipher = a, b
	}
	i := strings.LastIndex(cipher, "_SHA")
	if i < 0 {
		return exchange, cipher, ""
	}
	hash := cipher[i+1:]
	cipher = cipher[:i]
	if strings.Contains(cipher, "GCM") || strings.Contains(cipher, "POLY1305") {
		return exchange, cipher, ""
	}
	if hash == "SHA" {
		hash = "SHA1"
	}
	return exchange, cipher, "HMAC-" + hash
}
