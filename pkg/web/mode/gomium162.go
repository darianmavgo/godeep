package mode

import (
	_ "embed"
	"strings"
	"sync"
)

//go:embed gomium162.txt
var gomium162 string

// Today is what Gomium does in the mode chromium162 where its value alone
// doesn't say it. Chromium is "" where the value says what that does.
type Today struct {
	Same             bool
	Gomium, Chromium string
}

// Gomium162 is the text of gomium162.txt.
func Gomium162() string { return gomium162 }

var todays = sync.OnceValue(func() map[string]Today {
	out := map[string]Today{}
	for line := range strings.Lines(gomium162) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if strings.HasPrefix(line, "#") || len(f) < 3 {
			continue
		}
		t := Today{Same: f[1] == "yes", Gomium: f[2]}
		if len(f) > 3 {
			t.Chromium = f[3]
		}
		out[f[0]] = t
	}
	return out
})

// Today is what gomium162.txt has of a setting, in its own line or in that of
// those that begin so.
func (k Key) Today() (Today, bool) {
	if t, ok := todays()[k.Name]; ok {
		return t, true
	}
	if k.Used == "used" { // the others that begin so are not
		return Today{}, false
	}
	for at := len(k.Name); at > 0; {
		at = strings.LastIndexByte(k.Name[:at], '.')
		if t, ok := todays()[k.Name[:at+1]+"*"]; ok {
			return t, true
		}
	}
	return Today{}, false
}
