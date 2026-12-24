package value

import (
	"strings"
	"testing"
	"time"
)

// A page that is loaded again has its long texts again, in other memory. To
// read them one unit after the other takes no longer than the first time.
func TestUTF16OfAnEqualCopy(t *testing.T) {
	text := strings.Repeat("vidéo 1080p ", 1<<18)
	reads := func(s string) time.Duration {
		v := FromString(s)
		v.StrUnit(0)
		start := time.Now()
		for i := range 20000 {
			if c, ok := v.StrUnit(i); !ok || c != UTF16(text[:64])[i%12] {
				t.Fatalf("unit %d is %d, %v", i, c, ok)
			}
		}
		return time.Since(start)
	}
	first := reads(text)
	if again := reads(strings.Clone(text)); again > 50*first+200*time.Millisecond {
		t.Errorf("the copy took %v, the first %v", again, first)
	}
}
