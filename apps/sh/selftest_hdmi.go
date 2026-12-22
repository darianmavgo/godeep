package sh

import (
	"context"
	"time"
)

// testHDMISound plays through the HDMI port's monitor
// (drivers/apple/dcp.HDMI).
func testHDMISound(ctx context.Context, env Env) error {
	type tester interface {
		SoundTest(context.Context) (string, error)
	}
	if env.Dev == nil {
		return skipf("no device manager")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for end := time.Now().Add(15 * time.Second); ; {
		for _, s := range env.Dev.List() {
			if t, ok := s.Service.(tester); ok {
				note, err := t.SoundTest(ctx)
				if err != nil {
					return err
				}
				return passed{note}
			}
		}
		if time.Now().After(end) {
			return skipf("no HDMI port with sound")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
