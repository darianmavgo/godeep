package js

import (
	"context"
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/v8/value"
)

// atob and btoa (HTML §8.3). The functions here return null for what the
// prelude has to throw an error for. Bytes are characters up to U+00FF.

func (r *Runtime) initBase64() {
	fn := func(name string, f func(string) (string, bool)) {
		r.v8iso.RegisterHostFunc(name, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			if len(a) > 0 && a[0].Kind() == value.KindString {
				if s, ok := f(a[0].Str()); ok {
					return value.FromString(s), nil
				}
			}
			return value.Null(), nil
		})
	}
	fn("__atob", atob)
	fn("__btoa", btoa)
}

func atob(s string) (string, bool) {
	if strings.ContainsAny(s, "\t\n\f\r ") {
		s = strings.NewReplacer("\t", "", "\n", "", "\f", "", "\r", "", " ", "").Replace(s)
	}
	if len(s)%4 == 0 {
		s = strings.TrimSuffix(strings.TrimSuffix(s, "="), "=")
	}
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		return "", false
	}
	high := 0
	for _, c := range b {
		if c >= utf8.RuneSelf {
			high++
		}
	}
	if high == 0 {
		return string(b), true
	}
	out := make([]byte, 0, len(b)+high)
	for _, c := range b {
		out = utf8.AppendRune(out, rune(c))
	}
	return string(out), true
}

func btoa(s string) (string, bool) {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		c, n := rune(s[i]), 1
		if c >= utf8.RuneSelf {
			c, n = utf8.DecodeRuneInString(s[i:])
		}
		if c > 0xff { // also what is not UTF-8, half a surrogate pair
			return "", false
		}
		b = append(b, byte(c))
		i += n
	}
	return base64.StdEncoding.EncodeToString(b), true
}
