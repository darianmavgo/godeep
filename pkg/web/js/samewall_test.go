package js

import (
	"testing"
	"time"
)

// A time of the page is the same time of a recording, whenever it is turned into one, and
// 100 ms later is exactly that much later.
func TestSameWall(t *testing.T) {
	r := &Runtime{clock: wallClock{time.Now()}}
	at := r.wall(12.3)
	for range 100 {
		if again := r.wall(12.3); !again.Equal(at) {
			t.Fatalf("12.3 ms is %v, and then %v", at, again)
		}
	}
	if d := r.wall(112.3).Sub(at).Microseconds(); d != 100_000 {
		t.Errorf("100 ms later is %d µs later", d)
	}
}
