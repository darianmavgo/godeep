package skia

import (
	"testing"
	"time"
)

// What follows a z without a letter ends a path: it once held the page for ever.
func TestPathAfterClose(t *testing.T) {
	done := make(chan []int)
	go func() {
		var got []int
		for _, d := range []string{"M0 0H9V9z", "M0 0H9V9z 1 2 L3 3", "M0 0H9V9z)", "1 2 M0 0H9", "path('M0 0H9V9z')", `path("M0 0H9V9z")`} {
			got = append(got, len(svgOutline("path", map[string]string{"d": d}, 1)))
		}
		done <- got
	}()
	select {
	case got := <-done:
		for i, want := range []int{1, 1, 1, 0, 1, 1} {
			if got[i] != want {
				t.Errorf("path %d has %d parts, not %d", i, got[i], want)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it doesn't end")
	}
}
