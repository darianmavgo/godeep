package clock

import "time"

// Since is how long ago at was, which came from Now.
func Since(at time.Time) time.Duration { return Now().Sub(at) }
