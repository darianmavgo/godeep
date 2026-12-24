package fetch

import (
	"mime"
	"net/http"
	"strings"
)

// ContentType is the media type that an answer has. If it has several headers,
// or a list in one, the last that is a type counts, as in the Fetch Standard's
// "extract a MIME type"; an earlier charset holds for the same type.
func ContentType(h http.Header) string {
	all := strings.Join(h.Values("Content-Type"), ",")
	if !strings.Contains(all, ",") {
		return all
	}
	var last, kind, charset string
	for _, v := range splitList(all) {
		t, params, err := mime.ParseMediaType(v)
		if err != nil && t == "" || !strings.Contains(t, "/") || t == "*/*" {
			continue
		}
		last = v
		switch {
		case t != kind:
			kind, charset = t, params["charset"]
		case params["charset"] != "":
			charset = params["charset"]
		case charset != "":
			last += ";charset=" + charset
		}
	}
	if last == "" {
		return h.Get("Content-Type")
	}
	return last
}

// splitList cuts a header's list at its commas but not in quoted strings.
func splitList(s string) (out []string) {
	from, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quoted:
			i++
		case s[i] == '"':
			quoted = !quoted
		case s[i] == ',' && !quoted:
			out = append(out, strings.TrimSpace(s[from:i]))
			from = i + 1
		}
	}
	return append(out, strings.TrimSpace(s[from:]))
}
