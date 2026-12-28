package fetch

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"runtime"
	"strings"
	"syscall"
)

// Windows' own numbers: its texts are in the user's language.
var winsock = map[syscall.Errno]string{
	10013: "ERR_NETWORK_ACCESS_DENIED",
	10050: "ERR_INTERNET_DISCONNECTED",
	10051: "ERR_ADDRESS_UNREACHABLE",
	10053: "ERR_CONNECTION_ABORTED",
	10054: "ERR_CONNECTION_RESET",
	10060: "ERR_CONNECTION_TIMED_OUT",
	10061: "ERR_CONNECTION_REFUSED",
	10065: "ERR_ADDRESS_UNREACHABLE",
}

// saysOf are what the other systems and Go's libraries say, the narrower first.
var saysOf = []struct{ says, code string }{
	{"connection refused", "ERR_CONNECTION_REFUSED"},
	{"connection reset", "ERR_CONNECTION_RESET"},
	{"connection aborted", "ERR_CONNECTION_ABORTED"},
	{"network is down", "ERR_INTERNET_DISCONNECTED"},
	{"network is unreachable", "ERR_ADDRESS_UNREACHABLE"},
	{"no route to host", "ERR_ADDRESS_UNREACHABLE"},
	{"host is down", "ERR_ADDRESS_UNREACHABLE"},
	{"no such host", "ERR_NAME_NOT_RESOLVED"},
	{"tls: protocol version not supported", "ERR_SSL_VERSION_OR_CIPHER_MISMATCH"},
	{"tls: handshake failure", "ERR_SSL_VERSION_OR_CIPHER_MISMATCH"},
	{"unsupported protocol version", "ERR_SSL_VERSION_OR_CIPHER_MISMATCH"},
	{"tls: certificate required", "ERR_BAD_SSL_CLIENT_AUTH_CERT"},
	{"tls: bad certificate", "ERR_BAD_SSL_CLIENT_AUTH_CERT"},
	{"server gave HTTP response to HTTPS client", "ERR_SSL_PROTOCOL_ERROR"},
	{"tls: ", "ERR_SSL_PROTOCOL_ERROR"},
	{"malformed HTTP", "ERR_INVALID_HTTP_RESPONSE"},
	{"empty HTTP response", "ERR_EMPTY_RESPONSE"},
	{"server closed idle connection", "ERR_CONNECTION_CLOSED"},
	{"i/o timeout", "ERR_CONNECTION_TIMED_OUT"},
}

// ErrorCode is Chromium's name of err, without net::. Those of certificates begin with NET::.
func ErrorCode(err error) string {
	var (
		status  *StatusError
		dns     *net.DNSError
		errno   syscall.Errno
		timeout interface{ Timeout() bool }
		blocked *BlockedError
		named   interface{ NetError() string } // it says itself which one it is
	)
	switch {
	case errors.As(err, &status):
		return fmt.Sprintf("HTTP ERROR %d", status.Status)
	case errors.As(err, &named):
		return strings.TrimPrefix(named.NetError(), "net::")
	case errors.As(err, &blocked):
		return "ERR_BLOCKED_BY_RESPONSE" // ErrorToShortString: the page doesn't say why
	case errors.Is(err, ErrUnsafePort):
		return "ERR_UNSAFE_PORT"
	case errors.Is(err, ErrOffline):
		return "ERR_INTERNET_DISCONNECTED"
	case errors.Is(err, ErrRedirects):
		return "ERR_TOO_MANY_REDIRECTS"
	case errors.Is(err, ErrLocalNetwork):
		return "ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS"
	case strings.HasPrefix(err.Error(), "net::"):
		return strings.TrimPrefix(err.Error(), "net::")
	case errors.Is(err, fs.ErrNotExist):
		return "ERR_FILE_NOT_FOUND"
	case errors.As(err, &dns):
		return "ERR_NAME_NOT_RESOLVED"
	}
	if code := CertErrorCode(err); code != "" {
		return code
	}
	if runtime.GOOS == "windows" && errors.As(err, &errno) && winsock[errno] != "" {
		return winsock[errno]
	}
	for _, s := range saysOf {
		if strings.Contains(err.Error(), s.says) {
			return s.code
		}
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "ERR_ACCESS_DENIED"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "ERR_CONTENT_LENGTH_MISMATCH"
	case errors.Is(err, io.EOF):
		return "ERR_EMPTY_RESPONSE"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "ERR_TIMED_OUT"
	}
	return "ERR_FAILED"
}

// CertErrorCode is the name of what is wrong with a server's certificate, or "".
func CertErrorCode(err error) string {
	var (
		name    x509.HostnameError
		unknown x509.UnknownAuthorityError
		bad     x509.CertificateInvalidError
		any     *tls.CertificateVerificationError
	)
	switch {
	case errors.As(err, &name):
		return "NET::ERR_CERT_COMMON_NAME_INVALID"
	case errors.As(err, &unknown):
		return "NET::ERR_CERT_AUTHORITY_INVALID"
	case errors.As(err, &bad) && bad.Reason == x509.Expired:
		return "NET::ERR_CERT_DATE_INVALID"
	case errors.As(err, &bad), errors.As(err, &any):
		return "NET::ERR_CERT_INVALID"
	}
	return ""
}
