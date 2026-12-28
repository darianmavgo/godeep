package devtools

import "strings"

// errorNumbers are Chromium's numbers (net/base/net_error_list.h) of the errors that
// Gomium names.
var errorNumbers = map[string]int{
	"ERR_ABORTED":                                -3,
	"ERR_ACCESS_DENIED":                          -10,
	"ERR_ADDRESS_UNREACHABLE":                    -109,
	"ERR_BAD_SSL_CLIENT_AUTH_CERT":               -117,
	"ERR_BLOCKED_BY_CLIENT":                      -20,
	"ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS": -385,
	"ERR_BLOCKED_BY_RESPONSE":                    -27,
	"ERR_CERT_AUTHORITY_INVALID":                 -202,
	"ERR_CERT_COMMON_NAME_INVALID":               -200,
	"ERR_CERT_DATE_INVALID":                      -201,
	"ERR_CERT_INVALID":                           -207,
	"ERR_CONNECTION_ABORTED":                     -103,
	"ERR_CONNECTION_CLOSED":                      -100,
	"ERR_CONNECTION_FAILED":                      -104,
	"ERR_CONNECTION_REFUSED":                     -102,
	"ERR_CONNECTION_RESET":                       -101,
	"ERR_CONNECTION_TIMED_OUT":                   -118,
	"ERR_CONTENT_LENGTH_MISMATCH":                -354,
	"ERR_EMPTY_RESPONSE":                         -324,
	"ERR_FAILED":                                 -2,
	"ERR_FILE_NOT_FOUND":                         -6,
	"ERR_HTTP_RESPONSE_CODE_FAILURE":             -379,
	"ERR_INTERNET_DISCONNECTED":                  -106,
	"ERR_INVALID_HTTP_RESPONSE":                  -370,
	"ERR_INVALID_URL":                            -300,
	"ERR_NAME_NOT_RESOLVED":                      -105,
	"ERR_NETWORK_ACCESS_DENIED":                  -138,
	"ERR_SSL_PROTOCOL_ERROR":                     -107,
	"ERR_SSL_VERSION_OR_CIPHER_MISMATCH":         -113,
	"ERR_TIMED_OUT":                              -7,
	"ERR_TOO_MANY_REDIRECTS":                     -310,
	"ERR_UNKNOWN_URL_SCHEME":                     -302,
	"ERR_UNSAFE_PORT":                            -312,
}

// errorNumber is the number of what errorText says.
func errorNumber(text string) int {
	name, _, _ := strings.Cut(strings.TrimPrefix(text, "net::"), ".")
	if n := errorNumbers[name]; n != 0 {
		return n
	}
	return errorNumbers["ERR_FAILED"]
}
