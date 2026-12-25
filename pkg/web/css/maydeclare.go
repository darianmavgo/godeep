package css

import (
	"strings"
	"sync"
	"sync/atomic"
)

var (
	declareKnown sync.Map // property and value -> bool
	declareCount atomic.Int32
)

// mayDeclare reports whether a property can have a value. A declaration that is not so
// is left out, and one before it stays in force. Pages say the same things over and
// over, so the answers are kept.
func mayDeclare(prop, val string) bool {
	if ValueText == nil || strings.HasPrefix(prop, "--") {
		return true
	}
	key := prop + "\x00" + val
	if ok, have := declareKnown.Load(key); have {
		return ok.(bool)
	}
	_, ok := ValueText(prop, val)
	if len(key) < 200 && declareCount.Add(1) < 20000 {
		declareKnown.Store(key, ok)
	}
	return ok
}
