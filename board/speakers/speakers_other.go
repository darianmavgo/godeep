//go:build !windows || (!amd64 && !arm64)

package speakers

import (
	"context"
	"errors"
	"time"
)

// Speakers is the computer's default output device.
type Speakers struct {
	Log func(string) // hears what failed
}

// New returns nil: there is no driver for this system.
func New() *Speakers { return nil }

// Play fails.
func (*Speakers) Play(context.Context, func() (l, r float64, ok bool)) error {
	return errors.New("sound: there is no driver for this system")
}

// Delay is 0.
func (*Speakers) Delay() time.Duration { return 0 }

// DeviceRate is Rate: that is what plays here, if anything does.
func DeviceRate() int { return Rate }
