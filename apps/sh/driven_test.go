package sh

import (
	"testing"
	"time"
)

func TestDrivenSince(t *testing.T) {
	now := time.Now()
	if (*driven)(nil).since(now) || new(driven).since(now) {
		t.Error("nothing drove it")
	}
	d := new(driven)
	d.now()
	for _, c := range []struct {
		opened time.Duration
		want   bool
	}{{-time.Hour, true}, {30 * time.Second, true}, {2 * time.Minute, false}} {
		if got := d.since(now.Add(c.opened)); got != c.want {
			t.Errorf("a page opened %v from then: %v", c.opened, got)
		}
	}
}
