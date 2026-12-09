//go:build godeep

package kernel

import (
	"runtime/godeep"
	"sync/atomic"
	"time"
)

// adjustRuntimeWallClock shifts GOOS=godeep's runtime walltime() by delta
// without disturbing monotonic nanotime() or Go timers. Returns true because
// stdlib time.Now() now includes the shift directly.
func adjustRuntimeWallClock(delta time.Duration) bool {
	atomic.AddInt64(&godeep.WallOffset, int64(delta))
	return true
}

// setRuntimeWallClock sets GOOS=godeep's runtime walltime() to t without
// disturbing monotonic nanotime() or Go timers.
func setRuntimeWallClock(t time.Time) bool {
	if t.IsZero() {
		return false
	}
	delta := t.UnixNano() - time.Now().UnixNano()
	atomic.AddInt64(&godeep.WallOffset, delta)
	return true
}
