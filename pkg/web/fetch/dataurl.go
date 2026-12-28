package fetch

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
)

// SchemeOf is the scheme of an address that a browser knows, in small letters.
// It is "" for all else: on GoDeep NAME:path is a file of the volume NAME.
func SchemeOf(address string) string {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(address), ":")
	if !ok {
		return ""
	}
	switch scheme = strings.ToLower(scheme); scheme {
	case "http", "https", "file":
		if strings.HasPrefix(rest, "//") {
			return scheme
		}
	case "data":
		if strings.Contains(rest, ",") { // without one it's no data: address
			return scheme
		}
	case "about", "blob", "view-source", "javascript", "mailto", "tel":
		return scheme
	}
	return ""
}

// DataAddress is a data: address as the URL standard writes it: without line
// breaks and tabs, and with other control characters and what isn't ASCII
// escaped.
func DataAddress(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString("data:")
	hash := false
	for i := len("data:"); i < len(s); i++ {
		switch c := s[i]; {
		case c == '\t' || c == '\n' || c == '\r':
		case c < ' ' || c > '~', hash && c == '%' && !escapeAt(s, i): // Go refuses a stray % in a fragment
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			hash = hash || c == '#'
			b.WriteByte(c)
		}
	}
	return b.String()
}

func escapeAt(s string, i int) bool {
	return i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2])
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// data answers a request for a data: address, which holds its own answer
// (net/base/data_url.cc).
// Data is the file in a data: address.
func Data(address string) (*Response, error) { return data(http.MethodGet, address) }

func data(method, address string) (*Response, error) {
	if method != http.MethodGet {
		return nil, fmt.Errorf("fetch: method %s not supported for data:", method)
	}
	address, _, _ = strings.Cut(DataAddress(address), "#")
	kind, text, ok := strings.Cut(address[len("data:"):], ",")
	if !ok {
		return nil, fmt.Errorf("fetch: a data: address without a comma")
	}
	kind = strings.TrimSpace(kind)
	body := unescape(text)
	if semi := strings.LastIndexByte(kind, ';'); semi >= 0 && strings.EqualFold(strings.TrimLeft(kind[semi+1:], " "), "base64") {
		kind = strings.TrimSpace(kind[:semi])
		var err error
		if body, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.Join(strings.Fields(string(body)), ""), "=")); err != nil {
			return nil, fmt.Errorf("fetch: a data: address: %w", err)
		}
	}
	if strings.HasPrefix(kind, ";") {
		kind = "text/plain" + kind
	}
	if mt, _, _ := strings.Cut(kind, ";"); !strings.Contains(strings.Trim(strings.TrimSpace(mt), "/"), "/") {
		kind = "text/plain;charset=US-ASCII"
	}
	return &Response{URL: address, StatusCode: http.StatusOK, StatusText: "OK", Header: http.Header{"Content-Type": {kind}}, Body: body, Type: "basic"}, nil
}

// DataBytes is what a data: address holds.
func DataBytes(address string) ([]byte, error) {
	r, err := data(http.MethodGet, address)
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

// unescape decodes %41 and the like. A % that begins no such code stays.
func unescape(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && escapeAt(s, i) {
			c = fromHex(s[i+1])<<4 | fromHex(s[i+2])
			i += 2
		}
		out = append(out, c)
	}
	return out
}

func fromHex(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}
