//go:build !godeep

package kernel

import "time"

func adjustRuntimeWallClock(time.Duration) bool { return false }
func setRuntimeWallClock(time.Time) bool        { return false }
