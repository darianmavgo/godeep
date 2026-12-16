package dcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SelfTest (selftest TestDCP): the firmware is up, IOMFB finished its start
// sequence, and a swap of iBoot's own framebuffer completes. The note says
// how long the firmware ever waited for an answer: it crashes itself when
// that gets to about 90 ms.
func (s *Status) SelfTest(ctx context.Context) (string, error) {
	x := s.disp
	if x == nil {
		return "", errors.New("no display state")
	}
	for s.pending.Load() {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return "", fmt.Errorf("IOMFB still starting: %s", strings.Join(x.lines(), "; "))
		}
	}
	if x.conn == nil {
		return "", errors.New("IOMFB was never started (godeep.noiomfb?)")
	}
	st := x.conn.Stats()
	x.mu.Lock()
	modes := len(x.modes)
	x.mu.Unlock()
	switch {
	case st.Err != nil:
		return "", st.Err
	case modes == 0:
		return "", errors.New("the firmware listed no display modes")
	}
	note := fmt.Sprintf("%d modes; %d calls, %d callbacks, slowest answer %v (%s)", modes, st.Calls, st.Callbacks, st.Slowest, st.SlowestCallback)
	if x.cfg.Boot.Width == 0 {
		return note, nil
	}
	took, err := x.SwapBoot(ctx)
	if err != nil {
		return "", fmt.Errorf("swap: %w (%s)", err, note)
	}
	return fmt.Sprintf("%s; swap completed in %v", note, took), nil
}
