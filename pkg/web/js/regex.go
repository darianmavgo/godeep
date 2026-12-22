package js

import (
	"strings"
	"sync"

	"github.com/coregx/coregex"
)

type coregexCache struct {
	mu       sync.RWMutex
	compiled map[string]*coregex.Regexp
	rejected map[string]struct{}
}

var globalCoregex = &coregexCache{
	compiled: make(map[string]*coregex.Regexp, 64),
	rejected: make(map[string]struct{}, 32),
}

func (c *coregexCache) get(pattern, flags string) (*coregex.Regexp, bool) {
	key := flags + "\x00" + pattern
	c.mu.RLock()
	if re, ok := c.compiled[key]; ok {
		c.mu.RUnlock()
		return re, true
	}
	if _, bad := c.rejected[key]; bad {
		c.mu.RUnlock()
		return nil, false
	}
	c.mu.RUnlock()

	// Translate JS flags (i, m, s) to RE2 inline flags; skip unsupported syntax.
	var prefix strings.Builder
	if strings.ContainsRune(flags, 'i') {
		prefix.WriteByte('i')
	}
	if strings.ContainsRune(flags, 'm') {
		prefix.WriteByte('m')
	}
	if strings.ContainsRune(flags, 's') {
		prefix.WriteByte('s')
	}
	goPat := pattern
	if prefix.Len() > 0 {
		goPat = "(?" + prefix.String() + ")" + pattern
	}

	re, err := coregex.Compile(goPat)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if len(c.rejected) < 512 {
			c.rejected[key] = struct{}{}
		}
		return nil, false
	}
	if len(c.compiled) >= 512 {
		clear(c.compiled)
	}
	c.compiled[key] = re
	return re, true
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func (r *Runtime) initRegexHost() {
	r.Register("__coregex", r.coregexCall)
}

// coregexCall accelerates large-input ASCII JS RegExp.prototype.test/exec calls
// using github.com/coregx/coregex (SIMD prefilters + Lazy DFA, O(n) linear time).
// Returns nil when the pattern or input must fall back to QuickJS libregexp.
func (r *Runtime) coregexCall(a []any) (any, error) {
	if len(a) < 5 {
		return nil, nil
	}
	op := toStr(a[0])
	pattern := toStr(a[1])
	flags := toStr(a[2])
	input := toStr(a[3])
	start := toInt(a[4])
	if start < 0 || start > len(input) {
		if op == "test" {
			return false, nil
		}
		return []any{}, nil
	}
	// Only use coregex when input is pure ASCII so byte offsets == UTF-16 indices.
	if !isASCIIString(input) {
		return nil, nil
	}
	re, ok := globalCoregex.get(pattern, flags)
	if !ok {
		return nil, nil
	}
	slice := input[start:]
	switch op {
	case "test":
		if strings.ContainsRune(flags, 'g') {
			loc := re.FindStringIndex(slice)
			if loc == nil {
				return -1, nil
			}
			return start + loc[1], nil
		}
		return re.MatchString(slice), nil
	case "exec":
		loc := re.FindStringSubmatchIndex(slice)
		if loc == nil {
			return []any{}, nil
		}
		out := make([]any, len(loc))
		for i, v := range loc {
			if v < 0 {
				out[i] = -1
			} else {
				out[i] = start + v
			}
		}
		return out, nil
	}
	return nil, nil
}
