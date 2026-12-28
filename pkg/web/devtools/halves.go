package devtools

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/v8/value"
)

// A script may hold half of a surrogate pair. encoding/json makes U+FFFD of one; the
// engine's strings, and Chromium, keep it.

// source is the text of a script in a command.
type source string

func (s *source) UnmarshalJSON(b []byte) error {
	var plain string
	if err := json.Unmarshal(b, &plain); err != nil || !strings.Contains(plain, "\ufffd") {
		*s = source(plain)
		return err
	}
	in := string(b)
	out := make([]byte, 0, len(b))
	for i := 1; i < len(in)-1; {
		if in[i] != '\\' {
			out = append(out, in[i])
			i++
			continue
		}
		if in[i+1] == 'u' {
			r, _ := strconv.ParseUint(in[i+2:i+6], 16, 16)
			out = value.AppendRune(out, rune(r))
			i += 6
			continue
		}
		var c string
		if err := json.Unmarshal([]byte(`"`+in[i:i+2]+`"`), &c); err != nil {
			return err
		}
		out = append(out, c...)
		i += 2
	}
	*s = source(out)
	return nil
}
